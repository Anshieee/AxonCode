package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"axoncode/codegraph"
	"axoncode/internal/lsp"
)

// The graph builder re-execs the current binary. Mirror main's hidden command
// so the tool integration test exercises the real index instead of rerunning tests.
func init() {
	if len(os.Args) == 4 && os.Args[1] == "__codegraph-build" {
		if err := codegraph.BuildAndEncode(os.Args[2], os.Args[3], os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}

func TestProbeLSPDocker(t *testing.T) {
	t.Setenv("AXONCODE_LSP", "auto")
	var out strings.Builder
	if code := ProbeLSP(&out, "gopls", SandboxDocker); code != 1 || !strings.Contains(out.String(), "disabled") {
		t.Fatal(code, out.String())
	}
}

func graphFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for path, src := range map[string]string{
		"go.mod":  "module example.com/demo\n\ngo 1.22\n",
		"defs.go": "package demo\ntype A struct{}\ntype B struct{}\nfunc (A) Run() {}\nfunc (B) Run() {}\n",
		"use.go":  "package demo\nfunc F(){ A{}.Run() }\nfunc G(){ B{}.Run() }\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(src), 0644); err != nil {
			t.Fatal(err)
		}
	}
	prev := cgIndex
	commandWorkspace(t, root)
	SetCodeGraphRoot(root)
	t.Cleanup(func() { CloseLSP(); cgIndex = prev })
	return root
}

func TestLSPDiagnosticsServers(t *testing.T) {
	if testing.Short() {
		t.Skip("requires external language servers; run without -short")
	}
	for _, tc := range []struct{ exe, file, bad, good string }{
		{"csharp-ls", "Demo.cs", "class Demo { int x = ; }\n", "class Demo { int x = 1; }\n"},
		{"jdtls", "Demo.java", "class Demo { int x = ; }\n", "class Demo { int x = 1; }\n"},
		{"intelephense", "demo.php", "<?php function demo( { }\n", "<?php function demo() { }\n"},
		{"vscode-html-language-server", "demo.html", "<html><style>p { color: ; }</style></html>", "<html><style>p { color: red; }</style></html>"},
		{"vscode-css-language-server", "demo.css", "p { color: ; }", "p { color: red; }"},
		{"typescript-language-server", "demo.ts", "const value: number = 'bad';\n", "const value: number = 1;\n"},
		{"pyright-langserver", "demo.py", "value: int = 'bad'\n", "value: int = 1\n"},
	} {
		t.Run(tc.exe, func(t *testing.T) {
			if _, err := lsp.Resolve(tc.exe); err != nil {
				t.Skip(err)
			}
			t.Setenv("AXONCODE_LSP", "")
			root := graphFixture(t)
			if tc.exe == "csharp-ls" {
				if err := os.WriteFile(filepath.Join(root, "Demo.csproj"), []byte(`<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup></Project>`), 0644); err != nil {
					t.Fatal(err)
				}
			}
			check := func(src string) string {
				t.Helper()
				if err := os.WriteFile(filepath.Join(root, tc.file), []byte(src), 0644); err != nil {
					t.Fatal(err)
				}
				res := CodeGraph(map[string]any{"op": "diagnostics", "path": tc.file})
				if !res.Success {
					t.Fatal(res.Output)
				}
				t.Log(res.Output)
				return res.Output
			}
			if !strings.Contains(check(tc.bad), "[error]") {
				t.Fatal("missing diagnostic")
			}
			if strings.Contains(check(tc.good), "[error]") {
				t.Fatal("stale diagnostic")
			}
		})
	}
}

func TestGraphFallback(t *testing.T) {
	graphFixture(t)
	t.Setenv("AXONCODE_LSP", "off")
	r := CodeGraph(map[string]any{"op": "def", "name": "Run"})
	if !r.Success || !strings.Contains(r.Output, "A.Run") || !strings.Contains(r.Output, "B.Run") {
		t.Fatal(r)
	}
	r = CodeGraph(map[string]any{"op": "def", "name": "Run", "line": 2, "path": "use.go"})
	if !r.Success || !strings.Contains(r.Output, "回退") || !strings.Contains(r.Output, "A.Run") {
		t.Fatal(r)
	}
	r = CodeGraph(map[string]any{"op": "refs", "name": "Run", "path": "defs.go"})
	if r.Success || !strings.Contains(r.Output, "多个同名") {
		t.Fatal(r)
	}
	q := map[string]any{"op": "diagnostics", "path": "use.go"}
	if CodeGraph(q).Success {
		t.Fatal("disabled diagnostics reported clean")
	}
	t.Setenv("AXONCODE_LSP", "on")
	prev := CurrentSandboxMode()
	defer SetSandboxMode(prev)
	SetSandboxMode(SandboxDocker)
	if CodeGraph(q).Success || EditDiagnostics(t.Context(), "use.go") != "" {
		t.Fatal("host LSP used in docker mode")
	}
}

func TestLSPInstallBoundaries(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AXONCODE_LSP_GOPLS", "")
	t.Setenv("AXONCODE_LSP", "on")
	t.Setenv("PATH", filepath.Join(runtime.GOROOT(), "bin"))
	t.Setenv("AXONCODE_LSP_INSTALL", "ask")
	prev := CurrentSandboxMode()
	defer SetSandboxMode(prev)
	SetSandboxMode(SandboxOff)
	graphFixture(t)
	count := 0
	ctx := WithLSPInstallPrompt(t.Context(), func(context.Context, string) bool { count++; return false })
	EditDiagnostics(ctx, "use.go")
	args := map[string]any{"op": "diagnostics", "path": "use.go"}
	SetSandboxMode(SandboxDocker)
	codeGraphContext(ctx, args)
	if count != 0 {
		t.Fatal("automatic edits or Docker prompted")
	}
	SetSandboxMode(SandboxOff)
	result := codeGraphContext(ctx, args)
	if count != 1 || result.Success {
		t.Fatal(count, result)
	}
}

func TestMissingLSP(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AXONCODE_LSP_INSTALL", "off")
	graphFixture(t)
	t.Setenv("AXONCODE_LSP", "")
	t.Setenv("AXONCODE_LSP_GOPLS", "")
	t.Setenv("PATH", t.TempDir())
	for _, path := range []string{"../use.go", "missing.go"} {
		if r := CodeGraph(map[string]any{"op": "def", "name": "Run", "path": path, "line": 2}); r.Success {
			t.Fatal(r)
		}
	}
	r := CodeGraph(map[string]any{"op": "refs", "name": "Run", "path": "use.go", "line": 2})
	if !r.Success || !strings.Contains(r.Output, "回退") || !strings.Contains(r.Output, "gopls") {
		t.Fatal(r)
	}
}

func TestGraphToLSP(t *testing.T) {
	if testing.Short() {
		t.Skip("requires a real gopls process; run without -short")
	}
	if _, err := lsp.Resolve("gopls"); err != nil {
		t.Skip("gopls not installed")
	}
	t.Setenv("AXONCODE_LSP", "")
	root := graphFixture(t)
	r := Find("CodeGraph").ExecuteContext(t.Context(), map[string]any{"op": "refs", "path": "defs.go", "name": "A.Run"})
	if !r.Success || !strings.Contains(r.Output, "LSP refs") || !strings.Contains(r.Output, "use.go:2:") || strings.Contains(r.Output, "use.go:3:") {
		t.Fatal(r)
	}
	if err := os.WriteFile(filepath.Join(root, "use.go"), []byte("package demo\nfunc F(){ A{}.Oops() }\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if msg := EditDiagnostics(t.Context(), "use.go"); !strings.Contains(msg, "Oops") || !strings.Contains(msg, "[error]") {
		t.Fatal(msg)
	}
}

func TestProjectInventoryStatus(t *testing.T) {
	t.Setenv("AXONCODE_LSP", "auto")
	root := t.TempDir()
	defer CloseLSP()
	setLSPRoot(root)
	if res := lspProjects(t.Context(), "", 10); !res.Success {
		t.Fatal(res)
	}
	setLSPRoot(filepath.Join(root, "missing"))
	if res := lspProjects(t.Context(), "", 10); res.Success || res.Output == "" {
		t.Fatal(res)
	}
}
