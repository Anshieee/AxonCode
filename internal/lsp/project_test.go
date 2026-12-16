package lsp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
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
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(filepath.Join(root, "ONE", "src", "a.go")); err == nil {
			hits, err := m.Query(t.Context(), Query{Path: "ONE/src/a.go", Op: "diagnostics", ActiveOnly: true})
			if err != nil || len(hits) != 1 {
				t.Fatalf("case variant missed active worker: %v %v", hits, err)
			}
		}
	}
	if len(launched) != 2 || launched[0] != filepath.Join(root, "one") || launched[1] != filepath.Join(root, "two") {
		t.Fatal(launched)
	}
}

func TestProjectCancellation(t *testing.T) {
	m := New(t.TempDir(), direct)
	defer m.Close()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for _, ctx := range []context.Context{canceled, expired} {
		_, err := m.Query(ctx, Query{Path: "missing.cs", Op: "diagnostics"})
		if !errors.Is(err, ctx.Err()) || errors.Is(err, ErrInput) {
			t.Fatal(err)
		}
	}
}

func TestCSharpAncestorBudget(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "app/src/a.cs", "app/a.txt", "app/b.txt")
	remaining := 2
	for _, dir := range []string{"app/src", "app"} {
		f, err := os.Open(filepath.Join(root, dir))
		if err != nil {
			t.Fatal(err)
		}
		_, err = csharpMarkers(t.Context(), f, &remaining)
		f.Close()
		if dir == "app/src" && (err != nil || remaining != 1) {
			t.Fatal(err, remaining)
		}
		if dir == "app" && (err == nil || !strings.Contains(err.Error(), "预算")) {
			t.Fatal(err)
		}
	}
}

func TestProjectSymlinks(t *testing.T) {
	root := t.TempDir()
	fixture(t, root, "go.mod", "examples/a.go")
	for _, pair := range [][2]string{{"examples", "linked"}, {"examples/a.go", "linked.go"}} {
		if err := os.Symlink(filepath.Join(root, pair[0]), filepath.Join(root, pair[1])); err != nil {
			t.Skip(err)
		}
	}
	if inv := scan(t.Context(), root, 100); inv.Failed() || inv.partial || len(inv.projects) != 0 {
		t.Fatal(inv)
	}
	for _, path := range []string{"linked/a.go", "linked.go"} {
		if _, err := Explain(t.Context(), root, path); err == nil {
			t.Fatal(path)
		}
	}
}

func TestProjectAccessErrors(t *testing.T) {
	root := t.TempDir()
	if inv := Detect(filepath.Join(root, "missing")); !inv.Failed() || inv.partial {
		t.Fatal(inv)
	}
	dir := filepath.Join(root, "private")
	if err := os.Mkdir(dir, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if _, err := os.ReadDir(dir); !errors.Is(err, os.ErrPermission) {
		t.Skip("directory permissions not enforced")
	}
	if inv := scan(t.Context(), root, 100); inv.Failed() || !inv.partial {
		t.Fatal(inv)
	}
}

// A canceled edit may leave one project initializing. Another project using
// the same binary must still be able to complete a diagnostic request.
func TestIndependentProjectStartup(t *testing.T) {
	t.Setenv("AXONCODE_LSP_MAX_SERVERS", "2")
	root := t.TempDir()
	fixture(t, root, "one/go.mod", "one/a.go", "two/go.mod", "two/b.go")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	started, release := make(chan struct{}), make(chan struct{})
	m := New(root, func(dir, path string, args ...string) *exec.Cmd {
		if dir == filepath.Join(root, "one") {
			close(started)
			<-release
		}
		cmd := exec.Command(path, "-test.run=^TestPortableServer$")
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1", "AXONCODE_TEST_ROOT_URI="+fileURI(dir))
		return cmd
	})
	defer m.Close()
	defer close(release)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	edit, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := m.Query(edit, Query{Path: "one/a.go", Op: "diagnostics"}); done <- err }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("launch failed: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	hits, err := m.Query(ctx, Query{Path: "two/b.go", Op: "diagnostics"})
	if err != nil || len(hits) != 1 || filepath.ToSlash(hits[0].Path) != "two/b.go" {
		t.Fatal(hits, err)
	}
}

func TestInactiveEditSkipsDiscovery(t *testing.T) {
	// A missing workspace makes any attempt to inspect the filesystem observable.
	m := New(filepath.Join(t.TempDir(), "missing"), direct)
	defer m.Close()
	q := Query{Path: "file.cs", Op: "diagnostics", ActiveOnly: true}
	check := func() {
		t.Helper()
		if hits, err := m.Query(t.Context(), q); hits != nil || err != nil {
			t.Fatal(hits, err)
		}
	}
	check()
	m.workers[projectKey{"gopls", "."}] = &worker{phase: busy}
	check()
	q.Path = "../file.cs"
	if _, err := m.Query(t.Context(), q); !errors.Is(err, ErrInput) {
		t.Fatal(err)
	}
}

func TestCSharpMarkerBeforeTruncation(t *testing.T) {
	root := t.TempDir()
	// Every entry matches, so filesystem enumeration order cannot affect the test.
	for i := range 70 {
		fixture(t, root, fmt.Sprintf("app%02d.csproj", i))
	}
	for _, limit := range []int{1, 64, 65} {
		f, err := os.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		remaining := limit
		names, err := csharpMarkers(t.Context(), f, &remaining)
		f.Close()
		if err != nil || remaining != 0 || len(names) != limit || !slices.IsSorted(names) {
			t.Fatalf("limit %d: %v %v", limit, names, err)
		}
	}
}
