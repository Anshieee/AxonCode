package lsp

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
		write("global.json", `{"sdk":{"version":"8.0.408","rollForward":"disable"}}`)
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
	server := languages[filepath.Ext(file)].server
	q := Query{Path: file, Op: "diagnostics"}
	if target == "java" || target == "typescript" {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		t.Setenv("JDTLS_HOME", "")
		t.Setenv(executableKey(server), "")
		t.Setenv("AXONCODE_LSP_INSTALL", "allow")
		r := registry[server]
		t.Logf("%s %s %s", platform, server, r.version)
		if target == "typescript" {
			t.Log("typescript", typescriptVersion)
		}
		write(file, bad)
		m := New(root, direct)
		defer m.Close()
		if err := m.ensure(t.Context(), r, "", nil); err != nil {
			t.Fatal(err)
		}
		q.managed = true
	} else {
		path, err := exec.LookPath(server)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(executableKey(server), path)
		t.Log(platform, server, path)
	}
	check := func(src string, wantError bool) {
		t.Helper()
		write(file, src)
		m := New(root, direct)
		defer m.Close()
		items, err := m.Query(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Severity == 1 && item.Message != "" {
				if !wantError {
					t.Fatalf("unexpected diagnostic: %+v", item)
				}
				t.Log(item.Message)
				return
			}
		}
		if wantError {
			t.Fatalf("expected error for %s, got %+v", file, items)
		}
	}
	check(bad, true)
	check(good, false)
}
