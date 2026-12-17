package lsp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func menuAction(t *testing.T, r release, kind string) Action {
	t.Helper()
	for _, a := range r.service().Actions {
		if a.kind == kind {
			return a
		}
	}
	t.Fatalf("missing %s: %+v", kind, r.service())
	return Action{}
}

func managedFixture(t *testing.T) (*Manager, release, Query) {
	m, r, q := installFixture(t)
	m.fetch = func(_ context.Context, r release, stage string) error {
		return os.WriteFile(filepath.Join(stage, r.entry()), []byte(r.version), 0700)
	}
	if _, err := m.Apply(t.Context(), menuAction(t, r, "install")); err != nil {
		t.Fatal(err)
	}
	return m, r, q
}

func TestManagementLifecycle(t *testing.T) {
	m, r, q := managedFixture(t)
	ctx := t.Context()
	apply := func(kind string) {
		t.Helper()
		if _, err := m.Apply(ctx, menuAction(t, r, kind)); err != nil {
			t.Fatal(err)
		}
	}
	original := r.managed()
	if original == "" {
		t.Fatal("not active")
	}
	preview := menuAction(t, r, "update")
	if !strings.Contains(preview.Preview, r.latest().version) {
		t.Fatal(preview)
	}
	apply("pin")
	for _, a := range r.service().Actions {
		if a.kind == "update" {
			t.Fatal("pinned update")
		}
	}
	if _, err := m.Apply(ctx, preview); err == nil {
		t.Fatal("stale preview")
	}
	apply("unpin")
	if _, err := m.Query(ctx, q); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Apply(ctx, menuAction(t, r, "remove")); err == nil || !strings.Contains(err.Error(), "正在使用") {
		t.Fatal(err)
	}
	m.Close()
	apply("remove")
	if _, err := os.Stat(original); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	apply("install")
	if r.managed() == "" {
		t.Fatal("reinstall failed")
	}
}

func TestUpdateAndRollback(t *testing.T) {
	m, r, _ := managedFixture(t)
	ctx := t.Context()
	dir, _ := r.directory()
	old := r.managed()
	next := r.latest()
	// Exercise the real transaction even on Go 1.25 hosts without the newer compiler.
	install := func() error {
		cur, err := r.read(dir)
		if err != nil {
			t.Fatal(err)
		}
		return m.install(ctx, next, dir, cur)
	}
	command := m.command
	m.command = func(root, exe string, args ...string) *exec.Cmd { return exec.Command(filepath.Join(root, "missing")) }
	if err := install(); err == nil || !strings.Contains(err.Error(), "握手") || r.managed() != old {
		t.Fatal(err)
	}
	m.command = command
	if err := install(); err != nil {
		t.Fatal(err)
	}
	if got := r.managed(); got == old || got == "" {
		t.Fatal(got)
	}
	if _, err := m.Apply(ctx, menuAction(t, r, "rollback")); err != nil || r.managed() != old {
		t.Fatal(err)
	}
	release, err := hold(r.server, old)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for range 2 {
		if err := install(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = m.Apply(ctx, menuAction(t, r, "clean")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(old); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err = m.Apply(ctx, menuAction(t, r, "clean")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(old); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestConcurrentManagement(t *testing.T) {
	m, r, _ := managedFixture(t)
	a := menuAction(t, r, "pin")
	if r.latest().checkRuntime(t.Context()) == nil {
		a = menuAction(t, r, "update")
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := m.Apply(t.Context(), a); results <- err }()
	}
	first, second := <-results, <-results
	if (first == nil) == (second == nil) || r.managed() == "" {
		t.Fatal(first, second)
	}
}

func TestExternalReadOnly(t *testing.T) {
	for _, source := range []string{"PATH", "指定路径"} {
		t.Run(source, func(t *testing.T) {
			m, r, _ := managedFixture(t)
			bin := t.TempDir()
			path := filepath.Join(bin, r.entry())
			if err := os.WriteFile(path, []byte("external"), 0700); err != nil {
				t.Fatal(err)
			}
			if source == "PATH" {
				t.Setenv("PATH", bin)
			} else {
				t.Setenv(executableKey(r.server), path)
			}
			s := r.service()
			if !strings.Contains(s.Status, source+" · 只读") || !strings.Contains(s.Status, "托管 "+r.version) || !strings.Contains(s.Details, path) {
				t.Fatal(s)
			}
			if _, err := m.Apply(t.Context(), menuAction(t, r, "remove")); err != nil || r.managed() != "" {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "external" {
				t.Fatal(err)
			}
			if got, err := Resolve(r.server); err != nil || got != path {
				t.Fatal(got, err)
			}
		})
	}
}

func TestOnDemandAfterUninstall(t *testing.T) {
	m, r, _ := installFixture(t)
	m.fetch = func(_ context.Context, r release, stage string) error {
		return os.WriteFile(filepath.Join(stage, r.entry()), []byte(r.version), 0700)
	}
	confirm := func(context.Context, string) bool { return true }
	for range 2 {
		if err := m.ensure(t.Context(), r, "", confirm); err != nil || r.managed() == "" {
			t.Fatal("install", err)
		}
		if _, err := m.Apply(t.Context(), menuAction(t, r, "remove")); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRepairMissingOrChangedGeneration(t *testing.T) {
	m, r, _ := installFixture(t)
	m.fetch = func(_ context.Context, r release, stage string) error {
		return os.WriteFile(filepath.Join(stage, r.entry()), []byte("fixture"), 0700)
	}
	confirm := func(context.Context, string) bool { return true }
	ensure := func(failed string) string {
		t.Helper()
		if err := m.ensure(t.Context(), r, failed, confirm); err != nil {
			t.Fatal(err)
		}
		path := r.managed()
		if path == "" || path == failed {
			t.Fatal("not repaired", path)
		}
		return path
	}
	first := ensure("")
	if err := os.Remove(first); err != nil {
		t.Fatal(err)
	}
	second := ensure("")
	dir, _ := r.directory()
	cur, err := r.read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.install(t.Context(), r, dir, cur); err != nil {
		t.Fatal(err)
	}
	third := r.managed()
	if third == second {
		t.Fatal("expected a new generation")
	}
	ensure(third)
	if _, err = m.Apply(t.Context(), menuAction(t, r, "rollback")); err != nil || r.managed() != third {
		t.Fatal("rollback", err)
	}
	if err = os.Remove(third); err != nil {
		t.Fatal(err)
	}
	ensure("")
}

func TestApplyPinned(t *testing.T) {
	m, r, _ := managedFixture(t)
	if _, err := m.Apply(t.Context(), menuAction(t, r, "pin")); err != nil {
		t.Fatal(err)
	}
	a := menuAction(t, r, "unpin")
	for _, kind := range []string{"install", "update", "rollback"} {
		a.kind = kind
		a.target = r.latest().version
		if _, err := m.Apply(t.Context(), a); err == nil || !strings.Contains(err.Error(), "已固定") {
			t.Fatal(kind, err)
		}
	}
}

func TestRecoverInterruptedRemoval(t *testing.T) {
	m, r, _ := managedFixture(t)
	dir, _ := r.directory()
	cur, err := r.read(dir)
	if err != nil {
		t.Fatal(err)
	}
	active := cur.Active
	for _, id := range []string{r.version + "-111", r.version + "-222", r.version + "-333", "user-44"} {
		if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"manifest-123.tmp", "manifest-my.tmp", filepath.Join(r.version+"-111", stageMarker), filepath.Join(r.version+"-222", r.entry()), filepath.Join("user-44", r.entry())} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	attempts := 0
	_, err = prune(t.Context(), dir, cur, true, func(path string) error {
		attempts++
		if filepath.Base(path) == active {
			return os.ErrPermission
		}
		return os.RemoveAll(path)
	})
	if err == nil || attempts != 3 {
		t.Fatal(attempts, err)
	}
	cur, err = r.read(dir)
	if err != nil || len(cur.Pending) != 1 || cur.Pending[0] != active || cur.Active != "" {
		t.Fatal(cur, err)
	}
	if _, err = m.Apply(t.Context(), menuAction(t, r, "clean")); err != nil {
		t.Fatal(err)
	}
	cur, err = r.read(dir)
	if err != nil || len(cur.Pending) != 0 {
		t.Fatal(cur, err)
	}
	for _, name := range []string{active, "manifest-123.tmp", r.version + "-111", r.version + "-222"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"manifest-my.tmp", "user-44", r.version + "-333"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(name, err)
		}
	}
}

func TestLaunchReleaseByGeneration(t *testing.T) {
	cleanDiscovery(t)
	for _, server := range []string{"gopls", "pyright-langserver"} {
		r := registry[server]
		dir, _ := r.directory()
		next := r.latest()
		got := launchRelease(server, filepath.Join(dir, next.version+"-123", next.entry()))
		if got != next {
			t.Fatal(got)
		}
	}
}
