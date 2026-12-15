package lsp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, root string, files ...string) {
	t.Helper()
	for _, file := range files {
		path := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProjectDiscovery(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "go.work", "cmd/main.go", "api/go.mod", "api/src/a.go", "api/pom.xml", "api/src/A.java", "api/module/build.gradle.kts", "api/module/B.java", "ui/package.json", "ui/src/app.ts", "lib/App.sln", "lib/App.csproj", "lib/App.cs", "loose/x.py", "empty/pom.xml")
	for _, dir := range []string{"vendor", "NODE_MODULES", "target", "build", "dist", ".cache", "examples", "samples", "testdata", "fixtures"} {
		fixture(t, root, dir+"/go.mod", dir+"/a.go")
	}
	inv := scan(t.Context(), root, 512)
	if inv.partial || len(inv.projects) != 6 {
		t.Fatal(inv)
	}
	for _, p := range inv.projects {
		got, err := Explain(t.Context(), root, p.source)
		if err != nil || got != p.String() {
			t.Fatal(p, got, err)
		}
	}
	for _, want := range []string{`"."  gopls`, `"api"  gopls`, `"api"  jdtls`, `"api/module"  jdtls`, `"ui"  typescript-language-server`, `"App.csproj" "App.sln"`} {
		if !strings.Contains(inv.String(), want) {
			t.Fatal(want, inv)
		}
	}
	got, err := Explain(t.Context(), root, "loose/x.py")
	if err != nil || !strings.Contains(got, `"loose"  pyright-langserver`) {
		t.Fatal(got, err)
	}
	for _, file := range []string{"vendor/a.go", "../outside.go", "build/a.go", "missing.go"} {
		if _, err := Explain(t.Context(), root, file); err == nil {
			t.Fatal(file)
		}
	}
}

func TestScanLimits(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "go.mod", "a.go", "b.go")
	if !scan(t.Context(), root, 1).partial {
		t.Fatal("entry budget ignored")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !scan(ctx, root, 100).partial {
		t.Fatal("cancellation ignored")
	}
	t.Setenv("USERPROFILE", root)
	t.Setenv("HOME", root)
	if inv := Detect(root); inv.reason == "" || len(inv.projects) != 0 {
		t.Fatal(inv)
	}
	if _, err := Explain(t.Context(), root, "a.go"); err == nil {
		t.Fatal("accepted home")
	}
}

func TestSubprojectClients(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "one/go.mod", "one/src/a.go", "two/go.mod", "two/b.go")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	var launched []string
	m := New(root, func(dir, path string, args ...string) *exec.Cmd {
		launched = append(launched, dir)
		cmd := exec.Command(path, "-test.run=^TestPortableServer$")
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1", "AXONCODE_TEST_ROOT_URI="+fileURI(dir))
		return cmd
	})
	defer m.Close()
	for i, path := range []string{"one/src/a.go", "two/b.go", "two/b.go", "one/src/a.go"} {
		hits, err := m.Query(t.Context(), Query{Path: path, Op: "diagnostics", ActiveOnly: i == 1})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if len(hits) != 0 || len(launched) != 1 {
				t.Fatal(hits, launched)
			}
		} else if len(hits) != 1 || filepath.ToSlash(hits[0].Path) != path {
			t.Fatal(hits)
		}
	}
	if len(launched) != 2 || launched[0] != filepath.Join(root, "one") || launched[1] != filepath.Join(root, "two") {
		t.Fatal(launched)
	}
}
