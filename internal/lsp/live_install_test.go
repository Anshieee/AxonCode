package lsp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLiveInstall(t *testing.T) {
	target := os.Getenv("AXON_TEST_INSTALL")
	if testing.Short() || target == "" {
		t.Skip("requires explicit network access")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AXONCODE_LSP_INSTALL", "ask")
	for _, tc := range []struct{ server, file, content string }{
		{"gopls", "main.go", "package main\nfunc main(){}"},
		{"jdtls", "Example.java", "class Example {}"},
		{"pyright-langserver", "main.py", "x = 1"},
		{"typescript-language-server", "main.ts", "const x: number = 1;"},
		{"vscode-html-language-server", "index.html", "<p>example</p>"},
		{"vscode-css-language-server", "style.css", "p { color: red; }"},
		{"rust-analyzer", "main.rs", "fn main() {}"},
		{"clangd", "main.cpp", "int main() {}"},
		{"csharp-ls", "Example.cs", "class Example {}"},
		{"intelephense", "example.php", "<?php echo 1;"},
	} {
		if target != tc.server && !(target == "1" && (tc.server == "gopls" || tc.server == "jdtls")) {
			continue
		}
		t.Run(tc.server, func(t *testing.T) {
			r := registry[tc.server]
			if tc.server == "intelephense" && os.Getenv("AXON_TEST_ACCEPT_INTELEPHENSE_LICENSE") != "1" {
				t.Skip("requires explicit license acceptance")
			}
			if !r.supported() {
				t.Skip(platform)
			}
			t.Setenv(executableKey(tc.server), "")
			t.Setenv("JDTLS_HOME", "")
			// Exercise first installation even if a server is already on PATH.
			var dirs []string
			for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
				if _, err := exec.LookPath(filepath.Join(dir, tc.server)); err != nil || target != "1" {
					dirs = append(dirs, dir)
				}
			}
			t.Setenv("PATH", strings.Join(dirs, string(os.PathListSeparator)))
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, tc.file), []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/sample\ngo 1.25\n"), 0600); err != nil {
				t.Fatal(err)
			}
			m := New(root, func(dir, exe string, args ...string) *exec.Cmd {
				cmd := exec.Command(exe, args...)
				cmd.Dir = dir
				return cmd
			})
			defer m.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 9*time.Minute)
			defer cancel()
			confirm := func(_ context.Context, s string) bool { t.Log(s); return strings.Contains(s, r.source) }
			q := Query{Path: tc.file, Op: "diagnostics"}
			// A rustup proxy may share its directory with cargo and rustc.
			// Preserve the toolchain PATH for named installation checks.
			if target != "1" {
				if err := m.ensure(ctx, r, "", confirm); err != nil {
					t.Fatal(err)
				}
				q.managed = true
			}
			var err error
			if target == "1" {
				_, err = m.QueryWithInstall(ctx, q, confirm)
			} else {
				_, err = m.Query(ctx, q)
			}
			if err != nil || r.managed() == "" {
				t.Fatal(err, r.managed())
			}
		})
	}
}
