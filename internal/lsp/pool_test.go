package lsp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func poolFixture(t *testing.T, limit, timeout, block string) (*Manager, func() []*exec.Cmd) {
	t.Helper()
	root := t.TempDir()
	fixture(t, root, "Example.java", "one/go.mod", "one/a.go", "two/go.mod", "two/b.go")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	t.Setenv("AXONCODE_LSP_JDTLS", exe)
	t.Setenv("AXONCODE_LSP_MAX_SERVERS", limit)
	t.Setenv("AXONCODE_LSP_IDLE_TIMEOUT", timeout)
	var mu sync.Mutex
	var commands []*exec.Cmd
	m := New(root, func(dir, path string, args ...string) *exec.Cmd {
		cmd := direct(dir, path, "-test.run=^TestPortableServer$")
		cmd.Env = append(cmd.Environ(), "AXONCODE_TEST_STDIO=1", "GORACE=atexit_sleep_ms=0")
		if dir == root {
			cmd.Env = append(cmd.Env, "AXONCODE_TEST_BLOCK_METHOD="+block)
		}
		mu.Lock()
		commands = append(commands, cmd)
		mu.Unlock()
		return cmd
	})
	snapshot := func() []*exec.Cmd {
		mu.Lock()
		defer mu.Unlock()
		return append([]*exec.Cmd(nil), commands...)
	}
	t.Cleanup(func() {
		m.Close()
		if len(m.Status()) != 0 {
			t.Error(m.Status())
		}
		for _, cmd := range snapshot() {
			if cmd.ProcessState == nil {
				t.Error("process not waited for", cmd.Dir)
			}
		}
	})
	return m, snapshot
}

func waitPool(t *testing.T, m *Manager, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("unexpected server state: %+v", m.Status())
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func asyncDiagnostics(ctx context.Context, m *Manager, path string) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := m.Query(ctx, Query{Op: "diagnostics", Path: path})
		done <- err
	}()
	return done
}

func TestPoolIndependentStartup(t *testing.T) {
	m, commands := poolFixture(t, "2", "1m", "initialize")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	first := asyncDiagnostics(ctx, m, "Example.java")
	waitPool(t, m, func() bool { _, err := os.Stat(filepath.Join(m.root, "blocked")); return err == nil })
	second := asyncDiagnostics(ctx, m, "Example.java")
	waitPool(t, m, func() bool { s := m.Status(); return len(s) == 1 && s[0].Phase == starting && s[0].Queued == 1 })
	if err := <-asyncDiagnostics(ctx, m, "one/a.go"); err != nil {
		t.Fatal(err)
	}
	fixture(t, m.root, "release")
	for _, done := range []<-chan error{first, second} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if len(commands()) != 2 {
		t.Fatal("duplicate launch")
	}
}

func TestPoolBusyCancellationAndEviction(t *testing.T) {
	m, commands := poolFixture(t, "1", "100ms", "textDocument/diagnostic")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first := asyncDiagnostics(ctx, m, "Example.java")
	waitPool(t, m, func() bool { _, err := os.Stat(filepath.Join(m.root, "blocked")); return err == nil })
	short, stop := context.WithTimeout(ctx, 250*time.Millisecond)
	defer stop()
	if err := <-asyncDiagnostics(short, m, "one/a.go"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if s := m.Status(); len(s) != 1 || s[0].Phase != busy || len(commands()) != 1 {
		t.Fatal(s)
	}
	next := asyncDiagnostics(ctx, m, "two/b.go")
	waitPool(t, m, func() bool { s := m.Status(); return len(s) == 2 && s[0].Phase == "queued" && s[0].Root == "two" })
	fixture(t, m.root, "release")
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if err := <-next; err != nil {
		t.Fatal(err)
	}
	if cmds := commands(); len(cmds) != 2 || cmds[0].ProcessState == nil {
		t.Fatal("slot reused before shutdown")
	}
	waitPool(t, m, func() bool { return len(m.Status()) == 0 })
	if commands()[1].ProcessState == nil {
		t.Fatal("idle process not reaped")
	}
	q := Query{Op: "diagnostics", Path: "two/b.go", ActiveOnly: true}
	if hits, err := m.Query(ctx, q); err != nil || hits != nil || len(commands()) != 2 {
		t.Fatal(hits, err)
	}
	if err := <-asyncDiagnostics(ctx, m, q.Path); err != nil || len(commands()) != 3 {
		t.Fatal("restart", err)
	}
}

func TestPoolCloseDuringStartup(t *testing.T) {
	for range 3 {
		m, commands := poolFixture(t, "1", "1m", "initialize")
		first := asyncDiagnostics(t.Context(), m, "Example.java")
		waitPool(t, m, func() bool { _, err := os.Stat(filepath.Join(m.root, "blocked")); return err == nil })
		queued := asyncDiagnostics(t.Context(), m, "one/a.go")
		waitPool(t, m, func() bool { return len(m.Status()) == 2 })
		m.Close()
		m.Close()
		for _, done := range []<-chan error{first, queued} {
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		if cmds := commands(); len(cmds) != 1 || cmds[0].ProcessState == nil {
			t.Fatal("startup process leaked")
		}
	}
}

func TestPoolLeastRecentlyUsed(t *testing.T) {
	m, commands := poolFixture(t, "2", "1m", "")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for _, path := range []string{"one/a.go", "two/b.go", "one/a.go", "Example.java", "one/a.go"} {
		if _, err := m.Query(ctx, Query{Op: "diagnostics", Path: path}); err != nil {
			t.Fatal(err)
		}
	}
	if cmds := commands(); len(cmds) != 3 || cmds[1].ProcessState == nil {
		t.Fatal("did not reclaim least recently used server", m.Status())
	}
}

func TestPoolIdleCrashFreesSlot(t *testing.T) {
	m, commands := poolFixture(t, "1", "1m", "")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	q := Query{Op: "diagnostics", Path: "one/a.go"}
	if _, err := m.Query(ctx, q); err != nil {
		t.Fatal(err)
	}
	if err := commands()[0].Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitPool(t, m, func() bool {
		s := m.Status()
		return len(s) == 1 && s[0].Phase == backoff && !s[0].RetryAt.IsZero()
	})
	if _, err := m.Query(ctx, q); !errors.Is(err, errDisconnected) {
		t.Fatal(err)
	}
	if err := <-asyncDiagnostics(ctx, m, "two/b.go"); err != nil || len(commands()) != 2 {
		t.Fatal("backoff blocked independent root", err)
	}
}
