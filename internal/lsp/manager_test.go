package lsp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func direct(root, exe string, args ...string) *exec.Cmd {
	cmd := exec.Command(exe, args...)
	cmd.Dir = root
	return cmd
}

func TestLSPStartupTimeout(t *testing.T) {
	if os.Getenv("AXON_TEST_HUNG_LSP") == "1" {
		// Drain stdin but never reply to initialize.
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	if err := os.WriteFile(filepath.Join(root, "use.go"), []byte("package demo"), 0644); err != nil {
		t.Fatal(err)
	}
	var starts atomic.Int32
	m := New(root, func(root, exe string, args ...string) *exec.Cmd {
		starts.Add(1)
		cmd := direct(root, exe, "-test.run=^TestLSPStartupTimeout$")
		cmd.Env = append(cmd.Environ(), "AXON_TEST_HUNG_LSP=1")
		return cmd
	})
	defer m.Close()
	m.startupTimeout = func(string) time.Duration { return 250 * time.Millisecond }
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for range 2 {
		_, err := m.Query(ctx, Query{Op: "diagnostics", Path: "use.go"})
		if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || starts.Load() != 1 {
			t.Fatal(err, ctx.Err(), starts.Load())
		}
	}
}

func TestGopls(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a real gopls process; run without -short")
	}
	if _, err := Resolve("gopls"); err != nil {
		t.Skip("gopls not installed")
	}
	root := filepath.Join(t.TempDir(), "示例 #1")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, src string) {
		if err := os.WriteFile(filepath.Join(root, path), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/demo\n\ngo 1.22\n")
	write("types.go", "package demo\ntype A struct{}\ntype B struct{}\nfunc (A) Run() {}\nfunc (B) Run() {}\n")
	good := "package demo\nfunc F(){ _ = \"🌳\"; A{}.Run() }\nfunc G(){ B{}.Run() }\n"
	write("use.go", good)
	m := New(root, direct)
	defer m.Close()
	query := func(q Query) []Item {
		t.Helper()
		items, err := m.Query(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		t.Log(q, items)
		return items
	}
	def := Query{Path: "use.go", Op: "def", Name: "Run", Line: 2}
	if hits := query(def); len(hits) != 1 || hits[0].Path != "types.go" || hits[0].Line != 4 {
		t.Fatal(hits)
	}
	if hits := query(Query{Path: "types.go", Op: "refs", Name: "A.Run", Line: 4}); len(hits) != 1 || hits[0].Path != "use.go" || hits[0].Line != 2 {
		t.Fatal(hits)
	}
	diag := Query{Path: "use.go", Op: "diagnostics"}
	write("use.go", strings.Replace(good, "A{}.Run()", "A{}.Missing()", 1))
	if hits := query(diag); len(hits) == 0 || !strings.Contains(hits[0].Message, "Missing") {
		t.Fatal(hits)
	}
	write("use.go", good)
	if hits := query(diag); len(hits) != 0 {
		t.Fatal(hits)
	}
	if len(m.Status()) != 1 {
		t.Fatal("client not reused")
	}
	m.Close()
	if _, err := m.Query(t.Context(), def); err == nil {
		t.Fatal("closed manager accepted request")
	}
}

func TestAdditionalLanguageServers(t *testing.T) {
	for _, tc := range []struct{ ext, server, id, args string }{
		{".cs", "csharp-ls", "csharp", ""},
		{".java", "jdtls", "java", ""},
		{".php", "intelephense", "php", "--stdio"},
		{".phtml", "intelephense", "php", "--stdio"},
		{".html", "vscode-html-language-server", "html", "--stdio"},
		{".htm", "vscode-html-language-server", "html", "--stdio"},
		{".css", "vscode-css-language-server", "css", "--stdio"},
		{".less", "vscode-css-language-server", "less", "--stdio"},
		{".scss", "vscode-css-language-server", "scss", "--stdio"},
	} {
		l := languages[tc.ext]
		if l.server != tc.server || l.id != tc.id || strings.Join(l.args, " ") != tc.args {
			t.Errorf("%s: %+v", tc.ext, l)
		}
	}
}

func TestLocate(t *testing.T) {
	for _, tc := range []struct {
		src, name string
		col, want int
	}{
		{"🌳 变量.Run()", "Run", 0, 6}, {"aaa a", "a", 0, 4}, {"a a", "a", 0, -1}, {"a a", "a", 3, 2}, {"🌳", "", 2, -1},
	} {
		pos, err := locate("line\r\n"+tc.src, Query{Line: 2, Name: tc.name, Column: tc.col})
		if tc.want < 0 && err == nil || tc.want >= 0 && (err != nil || pos.Character != tc.want || pos.Line != 1) {
			t.Errorf("%+v: %+v %v", tc, pos, err)
		}
	}
}

func TestLocationResponses(t *testing.T) {
	root := t.TempDir()
	uri := fileURI(filepath.Join(root, "a #1.go"))
	for _, src := range []string{
		`{"uri":%q,"range":{"start":{"line":2,"character":5}}}`,
		`[{"targetUri":%q,"targetSelectionRange":{"start":{"line":2,"character":5}}}]`,
	} {
		items, err := locations(root, []byte(fmt.Sprintf(src, uri)))
		if err != nil || len(items) != 1 || items[0].Path != "a #1.go" || items[0].Line != 3 || items[0].Column != 6 {
			t.Fatal(items, err)
		}
	}
}

func TestBoundaries(t *testing.T) {
	root := t.TempDir()
	m := New(root, direct)
	defer m.Close()
	for _, path := range []string{"../outside.go", filepath.Join(t.TempDir(), "outside.go"), "foo.unknown"} {
		if _, err := m.Query(t.Context(), Query{Path: path, Op: "diagnostics"}); err == nil {
			t.Fatal(path)
		}
	}
	fixture(t, root, "a.go")
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	m.workers[projectKey{"gopls", "."}] = &worker{phase: busy}
	_, err := m.Query(ctx, Query{Path: "a.go", Op: "diagnostics"})
	if err != context.DeadlineExceeded {
		t.Fatal(err)
	}
}

func TestLSPCloseDisarmsDelayedKill(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := direct(root, exe, "-test.run=^TestPortableServer$")
	cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1", "GORACE=atexit_sleep_ms=0")
	var kills atomic.Int32
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := start(ctx, cmd, root, root, "gopls", func(*exec.Cmd) error {
		kills.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c.close()
	// Simulate a timeout callback that was scheduled but had not entered kill.
	c.kill()
	if cmd.ProcessState == nil || !cmd.ProcessState.Success() || kills.Load() != 0 {
		t.Fatal("kill after graceful exit", cmd.ProcessState, kills.Load())
	}
}
