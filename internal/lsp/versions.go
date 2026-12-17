package lsp

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

var generationPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*-[0-9]+$`)

func validGeneration(id, version string) bool {
	v, ok := generationVersion(id)
	return ok && v == version
}
func generationVersion(id string) (string, bool) {
	if !generationPattern.MatchString(id) {
		return "", false
	}
	return id[:strings.LastIndexByte(id, '-')], true
}

// A separate lock file survives deletion of the generation. Never unlink
// a lock file: concurrent openers must all lock the same inode.
func lease(dir, id string) *flock.Flock { return flock.New(filepath.Join(dir, "use-"+id+".lock")) }

func hold(server, exe string) (func(), error) {
	noop := func() {}
	r, ok := registry[server]
	if !ok {
		return noop, nil
	}
	dir, err := r.directory()
	if err != nil {
		return noop, nil
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil || !filepath.IsLocal(rel) {
		return noop, nil
	}
	id, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	if !generationPattern.MatchString(id) {
		return noop, nil
	}
	l := lease(dir, id)
	ok, err = l.TryRLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("版本正在清理，请重试")
	}
	if _, err = os.Stat(exe); err != nil {
		l.Unlock()
		return nil, err
	}
	return func() { l.Unlock() }, nil
}

type Action struct {
	Label, Preview       string
	server, kind, target string
	before               manifest
}
type Service struct {
	Name, Status, Details string

	Actions []Action
}

func Services() []Service {
	var result []Service
	for _, name := range slices.Sorted(maps.Keys(registry)) {
		result = append(result, registry[name].service())
	}
	return result
}

func external(server string) bool {
	if explicit(server) {
		return true
	}
	p, err := exec.LookPath(server)
	return err == nil && filepath.IsAbs(p)
}

func (r release) service() Service {
	s := r.managedService()
	if !external(r.server) {
		if s.Status == "" {
			s.Status = "未安装"
		}
		return s
	}
	label := "PATH · 只读"
	if explicit(r.server) {
		label = "指定路径 · 只读"
	}
	path, err := Resolve(r.server)
	if err != nil {
		path = err.Error()
	}
	if s.Status == "" {
		s.Status = label
		s.Details = path
		s.Actions = slices.DeleteFunc(s.Actions, func(a Action) bool { return a.kind != "clean" })
	} else {
		s.Status = label + " | " + s.Status
		s.Details = path + "\n托管目录 · " + s.Details
	}
	return s
}

func (r release) managedService() Service {
	s := Service{Name: r.server, Details: r.source + " · " + r.requirement}
	if !r.supported() {
		s.Status = "平台不支持"
		return s
	}
	dir, err := r.directory()
	if err != nil {
		s.Status = err.Error()
		return s
	}
	m, err := r.read(dir)
	if err != nil {
		s.Status = err.Error()
		return s
	}
	v := m.Versions[m.Active]
	add := func(kind, target, label, preview string) {
		s.Actions = append(s.Actions, Action{label, r.server + " · 托管 · " + preview, r.server, kind, target, m})
	}
	if m.Active == "" {
		for _, candidate := range r.catalog() {
			add("install", candidate.version, "安装 "+candidate.version, candidate.preview("安装 "+candidate.version))
		}
	} else {

		s.Status = "托管 " + v.Version
		s.Details = v.Source + " · " + v.Runtime + " · " + v.Digest
		if m.Pinned {
			s.Status += " · 已固定"
			add("unpin", "", "解除固定", "解除固定 "+v.Version)
		} else {
			if next := r.latest(); next.version != v.Version && r.known(v.Version) {
				add("update", next.version, "升级到 "+next.version, next.preview(v.Version+" → "+next.version))
			}
			add("pin", "", "固定 "+v.Version, "固定当前版本 "+v.Version)
		}
		if !m.Pinned {
			ids := slices.Sorted(maps.Keys(m.Versions))
			slices.SortStableFunc(ids, func(a, b string) int { return m.Versions[b].InstalledAt.Compare(m.Versions[a].InstalledAt) })
			if i := slices.Index(ids, m.Previous); i > 0 {
				ids[0], ids[i] = ids[i], ids[0]
			}
			for _, id := range ids {
				if id == m.Active {
					continue
				}
				old := m.Versions[id]
				add("rollback", id, "回滚到 "+old.Version+" · "+old.InstalledAt.Local().Format("2006-01-02 15:04"), v.Version+" → "+old.Version+" · "+old.Source)
			}
		}
		add("remove", "", "卸载", "卸载全部托管版本（"+fmt.Sprint(len(m.Versions))+" 个）")
	}
	version := r.version
	if m.Active != "" {
		version = v.Version
	}
	add("check", version, "检查运行环境", "检查 "+version+" 的本机运行时和安装条件")
	if _, err := os.Stat(dir); err == nil {
		add("clean", "", "清理缓存", "清理中断的下载和闲置历史，保留当前及上次版本")
	}
	return s
}

// Apply rechecks the entire preview under the same lock as on-demand installs.
func (m *Manager) Apply(ctx context.Context, a Action) (string, error) {
	r, ok := registry[a.server]
	if !ok {
		return "", errors.New("非托管服务，只读")
	}
	dir, err := r.directory()
	if err != nil {
		return "", err
	}
	if a.kind == "check" {
		target, err := r.forVersion(a.target)
		if err != nil {
			return "", err
		}
		return target.requirement + " · 检查通过", target.checkRuntime(ctx)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	lock := flock.New(filepath.Join(dir, "install.lock"))
	if ok, err := lock.TryLockContext(ctx, 100*time.Millisecond); err != nil || !ok {
		return "", fmt.Errorf("安装锁不可用: %v", err)
	}
	defer lock.Unlock()
	cur, err := r.read(dir)
	if err != nil {
		return "", err
	}
	if !slices.Equal(cur.Pending, a.before.Pending) || cur.Active != a.before.Active || cur.Pinned != a.before.Pinned || cur.Previous != a.before.Previous || !maps.Equal(cur.Versions, a.before.Versions) {
		return "", errors.New("安装状态已改变，请重新预览")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	if cur.Pinned && (a.kind == "install" || a.kind == "update" || a.kind == "rollback") {
		return "", errors.New("版本已固定，请先解除固定")
	}
	switch a.kind {
	case "install", "update":
		if policy := os.Getenv("AXONCODE_LSP_INSTALL"); policy != "" && policy != "ask" && policy != "allow" {
			return "", errors.New("AXONCODE_LSP_INSTALL 禁止安装")
		}
		target, err := r.forVersion(a.target)
		if err != nil {
			return "", err
		}
		if err = target.checkRuntime(ctx); err != nil {
			return "", err
		}
		if err = m.install(ctx, target, dir, cur); err != nil {
			return "", err
		}
		return a.Label + " 已完成", nil
	case "pin", "unpin":
		cur.Pinned = a.kind == "pin"
	case "rollback":
		v := cur.Versions[a.target]
		target, err := r.forVersion(v.Version)
		if err != nil {
			return "", err
		}
		if target.source != v.Source || target.entry() != v.Entry || !target.validDigest(v.Digest) {
			return "", errors.New("历史版本元数据校验失败")
		}
		if err = m.verify(ctx, target, filepath.Join(dir, a.target)); err != nil {
			return "", err
		}
		cur.Previous, cur.Active = cur.Active, a.target
	case "clean", "remove":
		return prune(ctx, dir, cur, a.kind == "remove", os.RemoveAll)
	default:
		return "", errors.New("未知操作")
	}
	return a.Label + " 已完成", cur.save(dir)
}

var manifestTemp = regexp.MustCompile(`^manifest-[0-9]+\.tmp$`)

// Recover interrupted commits under install.lock. Older installers removed
// the marker before rename, so require a catalog version and its exact entry.
func orphaned(dir string, cur manifest) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		id := e.Name()
		if _, live := cur.Versions[id]; live || !e.IsDir() {
			continue
		}
		version, ok := generationVersion(id)
		if !ok {
			continue
		}
		path := filepath.Join(dir, id)
		if f, err := os.Lstat(filepath.Join(path, stageMarker)); err == nil && f.Mode().IsRegular() {
			ids = append(ids, id)
			continue
		}
		for _, r := range registry[cur.Server].catalog() {
			if version != r.version {
				continue
			}
			if f, err := os.Lstat(filepath.Join(path, r.entry())); err == nil && f.Mode().IsRegular() {
				ids = append(ids, id)
			}
		}
	}
	return ids, nil
}

func prune(ctx context.Context, dir string, cur manifest, all bool, remove func(string) error) (string, error) {
	candidates, err := orphaned(dir, cur)
	if err != nil {
		return "", err
	}
	candidates = append(candidates, cur.Pending...)
	for id := range cur.Versions {
		if !all && (id == cur.Active || id == cur.Previous) {
			continue
		}
		if !validGeneration(id, cur.Versions[id].Version) {
			return "", fmt.Errorf("拒绝清理未知目录 %q", id)
		}
		candidates = append(candidates, id)
	}
	slices.Sort(candidates)
	var ids, paused []string
	for _, id := range slices.Compact(candidates) {
		l := lease(dir, id)
		ok, err := l.TryLock()
		if err != nil {
			return "", err
		}
		if !ok {
			if all {
				return "", fmt.Errorf("%s 正在使用，请关闭相关会话后再卸载", id)
			}
			paused = append(paused, id)
			continue
		}
		defer l.Unlock()
		ids = append(ids, id)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cleanupStages(dir, cur)
	if all {
		cur.Active = ""
		cur.Previous = ""
		cur.Pinned = false
	}
	for _, id := range ids {
		delete(cur.Versions, id)
	}
	if len(ids) == 0 {
		return fmt.Sprintf("已移除 0 个版本，跳过 %d 个使用中的版本", len(paused)), nil
	}
	// Commit the retry list before deleting any files. A crash or a partial
	// deletion leaves a durable record without exposing a broken installation.
	cur.Pending = slices.Clone(ids)
	for _, id := range paused {
		if _, live := cur.Versions[id]; !live {
			cur.Pending = append(cur.Pending, id)
		}
	}
	if err := cur.save(dir); err != nil {
		return "", err
	}
	var failures []error
	remaining := cur.Pending[len(ids):]
	for _, id := range ids {
		if err := remove(filepath.Join(dir, id)); err != nil {
			remaining = append(remaining, id)
			failures = append(failures, fmt.Errorf("%s 清理失败，可重新清理缓存: %w", id, err))
		}
	}
	removed := len(ids) - len(failures)
	cur.Pending = remaining
	if err := cur.save(dir); err != nil {
		failures = append(failures, err)
	}
	return fmt.Sprintf("已移除 %d 个版本，跳过 %d 个使用中的版本", removed, len(paused)), errors.Join(failures...)
}

func (a Action) Operation() string { return a.kind }
func (a Action) Server() string    { return a.server }
