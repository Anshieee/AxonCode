package lsp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only the explicit matrix invocation may download managed servers. Each
// snapshot gets a fresh connection: legacy pushes may omit the version.
func TestLSPMatrix(t *testing.T) {
	target := os.Getenv("AXON_TEST_LSP_MATRIX")
	if target == "" {
		t.Skip("set AXON_TEST_LSP_MATRIX to a required language")
	}
	if testing.Short() {
		t.Fatal("required LSP matrix cannot run with -short")
	}
	root := filepath.Join(t.TempDir(), "sample project")
	write := func(name, src string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var file, bad, good string
	switch target {
	case "go":
		write("go.mod", "module example.org/demo\ngo 1.25\n")
		file, bad, good = "demo.go", "package demo\nvar X int = false", "package demo\nvar X int = 1"
	case "java":
		file, bad, good = "Demo.java", "class Demo { int x = ; }", "class Demo { int x = 1; }"
	case "typescript":
		write("tsconfig.json", `{"compilerOptions":{"strict":true}}`)
		file, bad, good = "demo.ts", "const x: number = false;", "const x: number = 1;"
	case "rust":
		write("Cargo.toml", "[package]\nname='demo'\nversion='0.1.0'\nedition='2021'\n")
		file, bad, good = "src/main.rs", "fn main() { let x = ; }", "fn main() {}"
	case "c", "cpp":
		file = "demo." + target
		bad, good = "int main() { return missing; }", "int main() { return 0; }"
	case "csharp":
		// The temporary project is outside the checkout's SDK selection.
		if sdk := os.Getenv("DOTNET_SDK"); sdk != "" {
			write("global.json", fmt.Sprintf(`{"sdk":{"version":%q,"rollForward":"disable"}}`, sdk))
		}
		write("Demo.csproj", `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup></Project>`)
		write("Values.cs", "public class Values { public const int One = 1; }")
		file, bad, good = "Demo.cs", "class Demo { string x = Values.One; }", "class Demo { int x = Values.One; }"
		write(file, bad)
		cmd := exec.CommandContext(t.Context(), "dotnet", "restore", "Demo.csproj")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("restore: %v: %s", err, out)
		}
	default:
		t.Fatalf("unknown required language %q", target)
	}
	lang := languages[filepath.Ext(file)]
	r := registry[lang.server]
	m := New(root, direct)
	defer m.Close()
	var exe string
	if target == "java" || target == "typescript" {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("AXONCODE_LSP_INSTALL", "allow")
		if err := m.ensure(t.Context(), r, "", nil); err != nil {
			t.Fatal(err)
		}
		exe = r.managed()
		if exe == "" || launchRelease(r.server, exe).version != r.version {
			t.Fatalf("missing %s %s", r.server, r.version)
		}
		t.Log(platform, r.server, r.version)
		if target == "typescript" {
			t.Log("typescript", typescriptVersion)
		}
	} else {
		exe = matrixExecutable(t, r)
	}
	check := func(src string, wantError bool) {
		t.Helper()
		write(file, src)
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		c, err := m.startServer(ctx, r, lang, root, exe)
		if err != nil {
			t.Fatal(err)
		}
		defer c.close()
		defer c.stopUpdates()
		path := filepath.Join(root, file)
		if err := c.syncDocument(ctx, lang.id, path, src, true); err != nil {
			t.Fatal(err)
		}
		line := 0
		if wantError {
			line = 1
			if target == "go" {
				line = 2
			}
		}
		if err := waitMatrixDiagnostics(ctx, c, path, file, line); err != nil {
			t.Fatalf("%s (expected error line %d): %v", file, line, err)
		}
	}
	check(bad, true)
	check(good, false)
}

// Read the same version until the expected error arrives. A clean control
// needs a second pull or a quiet push window after a real publication.
func waitMatrixDiagnostics(ctx context.Context, c *client, path, file string, line int) error {
	doc := object{"uri": c.uri}
	var last []Item
	clean := false
	for {
		items, err := c.diagnostics(ctx, path, doc)
		if ctx.Err() != nil {
			return fmt.Errorf("%w, last diagnostics: %+v", ctx.Err(), last)
		}
		if err != nil && !errors.Is(err, ErrPending) {
			return err
		}
		if err == nil {
			last = items
			for _, it := range items {
				if it.Severity != 1 {
					continue
				}
				if line == 0 {
					return fmt.Errorf("unexpected error: %+v", it)
				}
				if it.Path == file && it.Line == line && it.Message != "" {
					return nil
				}
			}
			if line == 0 && !c.pull {
				return waitCleanPush(ctx, c)
			}
			if line == 0 && clean {
				return nil
			}
		}
		clean = line == 0 && err == nil
		if c.pull {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
}

func waitCleanPush(ctx context.Context, c *client) error {
	quiet := time.NewTimer(time.Second)
	defer quiet.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.conn.DisconnectNotify():
			return errDisconnected
		case <-quiet.C:
			return nil
		case ds := <-c.updates:
			for _, d := range ds {
				if d.Severity == 1 {
					return fmt.Errorf("late error: %s", d.Message)
				}
			}
			quiet.Reset(time.Second)
		}
	}
}

func matrixExecutable(t *testing.T, r release) string {
	t.Helper()
	run := func(tool string, args ...string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, tool, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", tool, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if r.server == "rust-analyzer" {
		// The compiler distribution pins its own component, independently
		// of the standalone date-tagged release in the installer catalog.
		toolchain := os.Getenv("RUSTUP_TOOLCHAIN")
		if toolchain == "" {
			t.Fatal("set RUSTUP_TOOLCHAIN to the pinned Rust version")
		}
		which := func(name string) string {
			return run("rustup", "which", "--toolchain", toolchain, name)
		}
		compiler, exe := which("rustc"), which(r.server)
		version := run(compiler, "--version")
		if !strings.HasPrefix(version, "rustc "+toolchain+" ") || filepath.Dir(exe) != filepath.Dir(compiler) {
			t.Fatalf("expected rust-analyzer from Rust %s, got %s (%s) and %s", toolchain, compiler, version, exe)
		}
		t.Log(platform, version, exe, run(exe, "--version"))
		return exe
	}
	exe, err := exec.LookPath(r.server)
	if err != nil {
		t.Fatal(err)
	}
	var version string
	switch r.server {
	case "gopls":
		version = run(exe, "version")
	case "clangd":
		version = run(exe, "--version")
	case "csharp-ls":
		version = run("dotnet", "tool", "list", "--tool-path", filepath.Dir(exe))
	default:
		t.Fatalf("no version check for %s", r.server)
	}
	t.Log(platform, exe, version)
	for _, row := range strings.Split(version, "\n") {
		fields := strings.Fields(row)
		if len(fields) >= 2 && (fields[0] == r.server || fields[0] == r.source) && fields[1] == r.version {
			return exe
		}
		if r.server == "clangd" && len(fields) >= 3 && fields[0] == "clangd" && fields[1] == "version" && fields[2] == r.version {
			return exe
		}
	}
	t.Fatalf("expected %s %s", r.server, r.version)
	return ""
}

func TestMatrixColdStart(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode string
		line int
	}{{"pull", 1}, {"push", 1}, {"push", 0}} {
		t.Run(fmt.Sprintf("%s/line%d", tc.mode, tc.line), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			root := t.TempDir()
			cmd := direct(root, exe, "-test.run=^TestPortableServer$")
			cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1", "AXONCODE_TEST_MATRIX_MODE="+tc.mode)
			c, err := start(ctx, cmd, root, root, "gopls", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.close()
			defer c.stopUpdates()
			path := filepath.Join(root, "demo.go")
			if err := c.syncDocument(ctx, "go", path, "package demo", true); err != nil {
				t.Fatal(err)
			}
			err = waitMatrixDiagnostics(ctx, c, path, "demo.go", tc.line)
			if tc.line == 0 {
				if err == nil || !strings.Contains(err.Error(), "late") {
					t.Fatalf("expected late error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
