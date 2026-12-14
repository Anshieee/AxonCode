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

type Query struct {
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

// Serialize document changes and requests so concurrent agents can't replace
// each other's snapshot between didOpen/didChange and the corresponding reply.
type Manager struct {
	root    string
	command Command
	busy    chan struct{}
	clients map[string]*client
	ctx     context.Context
	cancel  context.CancelFunc
}

func New(root string, command Command) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{root: root, command: command, busy: make(chan struct{}, 1), clients: make(map[string]*client), ctx: ctx, cancel: cancel}
}

func (m *Manager) Close() {
	m.cancel()
	m.busy <- struct{}{}
	defer func() { <-m.busy }()
	for k, c := range m.clients {
		c.close()
		delete(m.clients, k)
	}
}

func (m *Manager) Query(ctx context.Context, q Query) ([]Item, error) {
	lang, ok := languages[strings.ToLower(filepath.Ext(q.Path))]
	if !ok {
		return nil, fmt.Errorf("没有为 %s 配置语言服务器", filepath.Ext(q.Path))
	}
	timeout := 20 * time.Second
	if lang.server == "jdtls" || lang.server == "csharp-ls" {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	select {
	case m.busy <- struct{}{}:
		defer func() { <-m.busy }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if m.ctx.Err() != nil {
		return nil, m.ctx.Err()
	}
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
	if q.ActiveOnly && (m.clients[lang.server] == nil || m.clients[lang.server].disconnected()) {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	text, err := readDocument(m.root, path)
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c := m.clients[lang.server]
	if c != nil && c.disconnected() {
		c.close()
		delete(m.clients, lang.server)
		c = nil
	}
	if c == nil {
		command := lang.server
		if home := os.Getenv("JDTLS_HOME"); lang.server == "jdtls" && filepath.IsAbs(home) {
			command = filepath.Join(home, "bin", "jdtls")
		}
		exe, err := exec.LookPath(command)
		if err != nil {
			return nil, fmt.Errorf("找不到语言服务器 %s，请检查 PATH 或安装路径", command)
		}
		if !filepath.IsAbs(exe) {
			return nil, errors.New("LSP 需要绝对路径的可执行文件")
		}
		args := lang.args
		var dataDir string
		if lang.server == "jdtls" {
			// Eclipse locks its data directory. Do not share it with an IDE or another session.
			dataDir, err = os.MkdirTemp("", "axoncode-jdtls-")
			if err != nil {
				return nil, err
			}
			args = []string{"-data", dataDir}
		}
		cmd := m.command(m.root, exe, args...)
		if lang.server == "jdtls" {
			// A VS Code Java extension can bundle a newer runtime than the system JDK.
			// Scope its JAVA_HOME to this child only.
			if jre := bundledJavaHome(os.Getenv("JDTLS_HOME")); jre != "" {
				cmd.Env = append(cmd.Environ(), "JAVA_HOME="+jre)
			}
		}
		c, err = start(ctx, cmd, m.root, lang.server)
		if err != nil {
			if dataDir != "" {
				removeJDTData(dataDir)
			}
			return nil, fmt.Errorf("%s: %w", lang.server, err)
		}
		c.dataDir = dataDir
		m.clients[lang.server] = c
	}
	// jsonrpc2's pipe writes aren't context-aware. Kill an unresponsive
	// server on cancellation and create a fresh connection on the next call.
	abort := context.AfterFunc(ctx, c.kill)
	items, err := c.query(ctx, lang.id, filepath.Join(m.root, path), text, pos, q.Op)
	if !abort() || ctx.Err() != nil {
		c.kill()
		c.close()
		delete(m.clients, lang.server)
		return nil, ctx.Err()
	}
	return items, err
}

// Batch launchers can exit just before Java releases the last index handle.
func removeJDTData(dir string) {
	for i := 0; i < 5; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func bundledJavaHome(home string) string {
	home = filepath.Clean(home)
	if !filepath.IsAbs(home) || filepath.Base(home) != "server" || !strings.HasPrefix(filepath.Base(filepath.Dir(home)), "redhat.java-") {
		return ""
	}
	name := "java"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dir := filepath.Join(filepath.Dir(home), "jre")
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		jre := filepath.Join(dir, entry.Name())
		if info, err := os.Stat(filepath.Join(jre, "bin", name)); err == nil && info.Mode().IsRegular() {
			return jre
		}
	}
	return ""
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
