package lsp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

type ConfirmInstall func(context.Context, string) bool

type launchFailure struct {
	key       projectKey
	attempted string
	cause     error
}

func (f *launchFailure) Error() string { return f.cause.Error() }
func (f *launchFailure) Unwrap() error { return f.cause }

// QueryWithInstall is reserved for explicit semantic requests. A failed
// worker has already released its slot before we wait for a user or network.
func (m *Manager) QueryWithInstall(ctx context.Context, q Query, confirm ConfirmInstall) ([]Item, error) {
	items, err := m.Query(ctx, q)
	var failure *launchFailure
	if !errors.As(err, &failure) || q.ActiveOnly || q.Automatic || ctx.Err() != nil {
		return items, err
	}
	server := failure.key.server
	r, ok := registry[server]
	if !ok || explicit(server) || !r.supported() {
		return nil, fmt.Errorf("%w；%s", err, manual(server))
	}
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return nil, m.ctx.Err()
	}
	m.wg.Add(1)
	m.mu.Unlock()
	defer m.wg.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	if e := m.ensure(ctx, r, failure.attempted, confirm); e != nil {
		return nil, fmt.Errorf("%v；%w；%s", err, e, manual(server))
	}
	m.mu.Lock()
	if w := m.workers[failure.key]; w != nil && w.phase == backoff {
		delete(m.workers, failure.key)
	}
	m.mu.Unlock()
	q.managed = true
	items, err = m.Query(ctx, q)
	if errors.As(err, &failure) {
		return nil, fmt.Errorf("%w；%s", err, manual(server))
	}
	return items, err
}

type installKey struct {
	server, version, policy, digest string
}

type installAttempt struct {
	done      chan struct{}
	installed string
	err       error
}

func (m *Manager) ensure(ctx context.Context, r release, failed string, confirm ConfirmInstall) error {
	managed := r.managed()
	if managed != "" && managed != failed {
		return nil
	}
	policy := os.Getenv("AXONCODE_LSP_INSTALL")
	if policy != "allow" && (confirm == nil || policy != "" && policy != "ask") {
		return errors.New("未授权安装，可设置 AXONCODE_LSP_INSTALL=allow")
	}
	if policy == "" {
		policy = "ask"
	}
	if r.server == "intelephense" && confirm == nil {
		return errors.New("Intelephense 需要交互确认许可")
	}
	// Repairs follow the active release, including an explicitly upgraded pin.
	dir, err := r.directory()
	if err != nil {
		return err
	}
	current, err := r.read(dir)
	if err != nil {
		return err
	}
	version := r.version
	if current.Active != "" {
		version = current.Versions[current.Active].Version
	}
	r, err = r.forVersion(version)
	if err != nil {
		return err
	}
	key := installKey{r.server, r.version, policy, r.digest}
	m.mu.Lock()
	// A successful attempt only suppresses retries while that installation
	// exists. Explicit uninstall must permit a fresh prompt in this workspace.
	if prev := m.installs[key]; prev != nil {
		select {
		case <-prev.done:
			if prev.err == nil && (managed == "" || prev.installed != managed) {
				delete(m.installs, key)
			}
		default:
		}
	}
	if prev := m.installs[key]; prev != nil {
		m.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-prev.done:
			if prev.err == nil && failed != "" && failed == prev.installed {
				return errors.New("本会话已安装该版本，启动仍失败，请检查运行时和沙箱")
			}
			return prev.err
		}
	}
	if m.installs == nil {
		m.installs = make(map[installKey]*installAttempt)
	}
	a := &installAttempt{done: make(chan struct{})}
	m.installs[key] = a
	m.mu.Unlock()

	// Share one prompt across project roots. Remember refusal or failure for
	// this manager, but never turn a canceled request into a session decision.
	a.err = m.installLocked(ctx, r, failed, confirm, policy)
	if a.err == nil {
		a.installed = registry[r.server].managed()
	}
	m.mu.Lock()
	if ctx.Err() != nil || a.err == nil && a.installed == "" {
		delete(m.installs, key)
	}
	close(a.done)
	m.mu.Unlock()
	return a.err
}

func (m *Manager) installLocked(ctx context.Context, r release, failed string, confirm ConfirmInstall, policy string) error {
	if err := r.checkRuntime(ctx); err != nil {
		return err
	}
	dir, err := r.directory()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, "install.lock"))
	if ok, err := lock.TryLockContext(ctx, 100*time.Millisecond); !ok || err != nil {
		if err != nil {
			return err
		}
		return errors.New("安装锁不可用")
	}
	defer lock.Unlock()
	current, err := r.read(dir)
	if err != nil {
		return err
	}
	cleanupStages(dir, current)
	if path := registry[r.server].managed(); path != "" && path != failed {
		return nil
	}
	if current.Active != "" && current.Versions[current.Active].Version != r.version {
		return errors.New("托管版本已改变，请在 /lsp 中检查")
	}
	prompt := fmt.Sprintf("下载并安装 %s %s (%s, %s)？\n来源 %s\n目录 %s", r.server, r.version, platform, r.requirement, r.source, dir)
	if r.server == "typescript-language-server" {
		prompt += "\n同时安装 typescript@" + typescriptVersion
	}
	if r.server == "intelephense" {
		prompt += "\n请确认接受 Intelephense 许可条款 https://intelephense.com/"
	}
	if (policy != "allow" || r.server == "intelephense") && !confirm(ctx, prompt) {
		return errors.New("已跳过安装")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	return m.install(ctx, r, dir, current)
}

// Only reap our own interrupted staging directories under the writer lock.
// Previous activated generations may still have live readers.
const stageMarker = ".axoncode-installing"

func cleanupStages(dir string, current manifest) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if manifestTemp.MatchString(name) && entry.Type().IsRegular() {
			_ = os.Remove(filepath.Join(dir, name))
			continue
		}
		if !entry.IsDir() || !strings.HasPrefix(name, ".stage-") {
			continue
		}
		if _, known := current.Versions[name]; known {
			continue
		}
		path := filepath.Join(dir, name)
		if f, err := os.Lstat(filepath.Join(path, stageMarker)); err == nil && f.Mode().IsRegular() {
			removeTempDir(path)
		}
	}
}

func (m *Manager) install(ctx context.Context, r release, dir string, current manifest) error {
	stage, err := os.MkdirTemp(dir, ".stage-")
	if err != nil {
		return err
	}
	defer func() {
		if stage != "" {
			removeTempDir(stage)
		}
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	marker := filepath.Join(stage, stageMarker)
	if err = os.WriteFile(marker, nil, 0600); err != nil {
		return err
	}
	digest, err := m.prepareRelease(ctx, r, stage)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = m.verify(ctx, r, stage); err != nil {
		return err
	}
	id := r.version + "-" + strings.TrimPrefix(filepath.Base(stage), ".stage-")
	dest := filepath.Join(dir, id)
	if err = os.Rename(stage, dest); err != nil {
		return err
	}
	stage = dest
	current.Versions[id] = installation{r.version, r.source, digest, r.requirement, r.entry(), time.Now().UTC()}
	current.Previous, current.Active = current.Active, id
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = current.save(dir); err != nil {
		return err
	}
	stage = ""
	// Keep the ownership marker through rename and manifest commit.
	_ = os.Remove(filepath.Join(dest, stageMarker))
	return nil
}

func (m *Manager) verify(ctx context.Context, r release, stage string) error {
	// Validate a private candidate against an empty project. No project code
	// or shared Eclipse state participates in deciding what to activate.
	probeRoot, err := os.MkdirTemp("", "axoncode-install-probe-")
	if err != nil {
		return err
	}
	defer removeTempDir(probeRoot)
	probeCtx, cancel := context.WithTimeout(ctx, m.startupTimeout(r.server))
	defer cancel()
	lang, _ := serverLanguage(r.server)
	c, err := m.startServer(probeCtx, r, lang, probeRoot, filepath.Join(stage, r.entry()))
	if err != nil {
		return fmt.Errorf("安装握手失败: %w", err)
	}
	c.close()
	return ctx.Err()
}
