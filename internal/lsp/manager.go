// Package lsp provides workspace-scoped, read-only language server queries.
package lsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type language struct {
	server, id string
	args       []string
}

var languages = map[string]language{
	".java":  {"jdtls", "java", nil},
	".cs":    {"csharp-ls", "csharp", nil},
	".php":   {"intelephense", "php", []string{"--stdio"}},
	".phtml": {"intelephense", "php", []string{"--stdio"}},
	".html":  {"vscode-html-language-server", "html", []string{"--stdio"}},
	".htm":   {"vscode-html-language-server", "html", []string{"--stdio"}},
	".css":   {"vscode-css-language-server", "css", []string{"--stdio"}},
	".scss":  {"vscode-css-language-server", "scss", []string{"--stdio"}},
	".less":  {"vscode-css-language-server", "less", []string{"--stdio"}},
	".go":    {"gopls", "go", nil},
	".rs":    {"rust-analyzer", "rust", nil},
	".py":    {"pyright-langserver", "python", []string{"--stdio"}},
	".ts":    {"typescript-language-server", "typescript", []string{"--stdio"}},
	".tsx":   {"typescript-language-server", "typescriptreact", []string{"--stdio"}},
	".js":    {"typescript-language-server", "javascript", []string{"--stdio"}},
	".jsx":   {"typescript-language-server", "javascriptreact", []string{"--stdio"}},
	".c":     {"clangd", "c", nil},
	".h":     {"clangd", "cpp", nil},
	".cc":    {"clangd", "cpp", nil},
	".cpp":   {"clangd", "cpp", nil},
	".hpp":   {"clangd", "cpp", nil},
}

// ErrInput marks invalid positions and unreadable paths. A name-only
// fallback would obscure the mistake and could select a different symbol.
var ErrInput = errors.New("LSP 输入无效")

var ErrPending = errors.New("诊断准备中，请稍后重试")
var errDisconnected = errors.New("语言服务器已断开，请稍后重试")

type Query struct {
	managed        bool // retry the verified installation if a PATH server failed
	Automatic      bool // edit feedback must never prompt or install
	Op, Path, Name string
	ActiveOnly     bool // skip automatic checks until the server has been used
	Line, Column   int  // 1-based, UTF-16. Column may be inferred from a unique name.
}

type Item struct {
	Path         string
	Line, Column int
	Severity     int
	Message      string
}

type Command func(root, executable string, args ...string) *exec.Cmd

// One worker owns each project/server pair, including its document state and startup.
// A caller can stop waiting even when initialization or a pipe write blocks.
// Queue time counts toward the caller's budget. Keep document changes and
// their queries together so another request cannot replace the snapshot.
type Manager struct {
	root           string
	command        Command
	startupTimeout func(string) time.Duration
	fetch          func(context.Context, release, string) error
	ctx            context.Context
	cancel         context.CancelFunc
	mu             sync.Mutex
	workers        map[projectKey]*worker
	installs       map[installKey]*installAttempt // protected by mu
	pending        []*request
	limit          int
	idleTimeout    time.Duration
	retryDelay     time.Duration
	KillTree       func(*exec.Cmd) error // optional process group cleanup, set before first query
	wg             sync.WaitGroup
}

type request struct {
	key   projectKey
	dir   string
	ctx   context.Context
	lang  language
	q     Query
	reply chan response
}

type response struct {
	items []Item
	err   error
}

func New(root string, command Command) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{
		root: root, command: command, fetch: fetchRelease,
		startupTimeout: serverTimeout,
		ctx:            ctx, cancel: cancel, workers: make(map[projectKey]*worker),
		limit: serverLimit(), idleTimeout: idleTimeout(), retryDelay: 5 * time.Second,
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	m.cancel()
	m.pending = nil
	m.mu.Unlock()
	m.wg.Wait()
}

func serverTimeout(server string) time.Duration {
	if server == "jdtls" || server == "csharp-ls" {
		return 60 * time.Second
	}
	return 20 * time.Second
}

// An automatic edit cannot start a server. Avoid even opening the workspace
// unless a worker for this language could already own the document.
func (m *Manager) hasWorker(server string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for key := range m.workers {
		if key.server == server {
			return true
		}
	}
	return false
}

func (m *Manager) Query(ctx context.Context, q Query) ([]Item, error) {
	lang, ok := languages[strings.ToLower(filepath.Ext(q.Path))]
	if !ok {
		return nil, fmt.Errorf("没有为 %s 配置语言服务器", filepath.Ext(q.Path))
	}
	ctx, cancel := context.WithTimeout(ctx, serverTimeout(lang.server))
	defer cancel()
	path := filepath.Clean(q.Path)
	if filepath.IsAbs(path) {
		var err error
		path, err = filepath.Rel(m.root, path)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInput, err)
		}
	}
	if !filepath.IsLocal(path) {
		return nil, fmt.Errorf("%w: 只允许工作区内的文件", ErrInput)
	}
	if q.ActiveOnly && !m.hasWorker(lang.server) {
		return nil, m.ctx.Err()
	}
	q.Path = path
	// Resolve before locking: unrelated projects must be able to start in parallel.
	project, err := projectForFile(ctx, m.root, path, lang.server)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrInput, err)
	}
	key := project.projectKey
	// Fold only the lookup key. Keep the original spelling for cwd and LSP URIs.
	if runtime.GOOS == "windows" {
		key.dir = strings.ToLower(key.dir)
	}
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return nil, m.ctx.Err()
	}
	r := &request{key: key, dir: project.dir, ctx: ctx, lang: lang, q: q, reply: make(chan response, 1)}
	m.pending = append(m.pending, r)
	m.schedule()
	m.mu.Unlock()
	select {
	case result := <-r.reply:
		return result.items, result.err
	case <-ctx.Done():
		m.mu.Lock()
		m.schedule() // discard canceled entries even if all servers are busy
		m.mu.Unlock()
		return nil, ctx.Err()
	case <-m.ctx.Done():
		return nil, m.ctx.Err()
	}
}

type serverState struct {
	client  *client
	failure error
}

func (s *serverState) failed(err error) {
	if s.client != nil {
		s.client.kill()
		s.client.close()
		s.client = nil
	}
	s.failure = err
}

func (m *Manager) run(w *worker, s *serverState, r *request) ([]Item, error) {
	ctx, q, lang := r.ctx, r.q, r.lang
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.client != nil && s.client.disconnected() {
		s.failed(errDisconnected)
		if q.ActiveOnly {
			return nil, nil
		}
		return nil, s.failure
	}
	if q.ActiveOnly && s.client == nil {
		return nil, nil
	}
	text, err := readDocument(m.root, q.Path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInput, err)
	}
	var pos position
	if q.Op != "diagnostics" {
		pos, err = locate(text, q)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInput, err)
		}
	}
	if s.client == nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		exe, resolveErr := Resolve(lang.server)
		if q.managed && !explicit(lang.server) {
			exe = registry[lang.server].managed()
			if exe == "" {
				resolveErr = errors.New("managed installation unavailable")
			}
		}
		if resolveErr != nil {
			err = fmt.Errorf("%s: %w (axoncode lsp doctor)", lang.server, resolveErr)
		} else {
			launchCtx, cancel := context.WithTimeout(m.ctx, m.startupTimeout(lang.server))
			var release func()
			release, err = hold(lang.server, exe)
			if err == nil {
				s.client, err = m.startServer(launchCtx, launchRelease(lang.server, exe), lang, filepath.Join(m.root, w.dir), exe)
				if err != nil {
					release()
				} else {
					s.client.release = release
				}
			}
			cancel()
		}
		if err != nil {
			err = &launchFailure{r.key, exe, err}
			s.failed(err)
			return nil, err
		}
		m.mu.Lock()
		w.phase = busy
		m.mu.Unlock()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// JSON-RPC writes ignore cancellation. Bound a stuck transport separately
	// from the caller's deadline, and interrupt it on workspace shutdown.
	c := s.client
	watchdog, stop := context.WithTimeout(m.ctx, serverTimeout(lang.server)+time.Second)
	defer stop()
	abort := context.AfterFunc(watchdog, c.kill)
	items, err := c.query(ctx, lang.id, filepath.Join(m.root, q.Path), text, pos, q.Op)
	if !abort() || c.disconnected() {
		s.failed(errDisconnected)
		return nil, s.failure
	}
	if err == nil && q.Op == "diagnostics" {
		current, e := readDocument(m.root, q.Path)
		if e != nil || current != text {
			return nil, ErrPending
		}
	}
	return items, err
}

func (m *Manager) startServer(ctx context.Context, r release, lang language, root, exe string) (*client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var err error
	var dataDir string
	if lang.server == "jdtls" {
		// Eclipse locks its data directory. Do not share it with an IDE or another session.
		dataDir, err = os.MkdirTemp("", "axoncode-jdtls-")
		if err != nil {
			return nil, err
		}
	}
	exe, args, err := launchArgs(r, exe, dataDir, lang.args)
	if err != nil {
		if dataDir != "" {
			removeTempDir(dataDir)
		}
		return nil, err
	}
	cmd := m.command(root, exe, args...)
	c, err := start(ctx, cmd, root, m.root, lang.server, m.KillTree)
	if err != nil {
		if dataDir != "" {
			removeTempDir(dataDir)
		}
		return nil, fmt.Errorf("%s: %w", lang.server, err)
	}
	c.dataDir = dataDir
	return c, nil
}

// Batch launchers can exit just before Java releases the last index handle.
func removeTempDir(dir string) {
	for i := 0; i < 5; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readDocument(root, path string) (string, error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return "", err
	}
	defer r.Close()
	info, err := r.Stat(path)
	if err != nil {
		return "", err
	}
	const limit = 2 << 20
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", errors.New("LSP 仅支持 2 MiB 以内的普通文件")
	}
	f, err := r.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if len(b) > limit || !utf8.Valid(b) {
		return "", errors.New("LSP 文件过大或非 UTF-8")
	}
	return string(b), nil
}

func locate(text string, q Query) (position, error) {
	if q.Line < 1 || q.Column < 0 {
		return position{}, errors.New("行列从 1 开始")
	}
	for i := 1; i < q.Line; i++ {
		_, rest, ok := strings.Cut(text, "\n")
		if !ok {
			return position{}, errors.New("line 超出文件范围")
		}
		text = rest
	}
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSuffix(line, "\r")
	name := q.Name
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	col, match := 0, -1
	ident := func(r rune) bool {
		return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r)
	}
	var prev rune
	for i, r := range line {
		if q.Column == col+1 {
			return position{q.Line - 1, col}, nil
		}
		if q.Column == 0 && name != "" && !ident(prev) && strings.HasPrefix(line[i:], name) {
			next, _ := utf8.DecodeRuneInString(line[i+len(name):])
			if !ident(next) {
				if match >= 0 {
					return position{}, errors.New("该行有多个同名符号，请指定 column")
				}
				match = col
			}
		}
		col += utf16.RuneLen(r)
		prev = r
	}
	if q.Column == 0 && match >= 0 {
		return position{q.Line - 1, match}, nil
	}
	return position{}, errors.New("请指定有效的 column (UTF-16) 或该行唯一的 name")
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func fileURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

func uriPath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" {
		return ""
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) > 2 && p[2] == ':' {
		p = strings.TrimPrefix(p, "/")
	}
	return filepath.FromSlash(p)
}
