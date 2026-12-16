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

func TestPoolDocumentFIFO(t *testing.T) {
	m, commands := poolFixture(t, "1", "1m", "initialize")
	fixturePath := filepath.Join(m.root, "Example.java")
	if err := os.WriteFile(fixturePath, []byte("class Example {}"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	submit := func(ctx context.Context) <-chan response {
		done := make(chan response, 1)
		go func() {
			items, err := m.Query(ctx, Query{Op: "def", Path: "Example.java", Line: 1, Column: 1})
			done <- response{items, err}
		}()
		return done
	}
	first := submit(ctx)
	waitPool(t, m, func() bool { _, err := os.Stat(filepath.Join(m.root, "blocked")); return err == nil })
	replies := []<-chan response{first}
	canceled, stop := context.WithCancel(ctx)
	defer stop()
	var skipped <-chan response
	for i := 1; i <= 5; i++ {
		if i == 2 {
			skipped = submit(canceled)
		} else {
			replies = append(replies, submit(ctx))
		}
		waitPool(t, m, func() bool { s := m.Status(); return len(s) == 1 && s[0].Queued == i })
	}
	stop()
	if res := <-skipped; !errors.Is(res.err, context.Canceled) {
		t.Fatal(res)
	}
	fixture(t, m.root, "release")
	for i, reply := range replies {
		res := <-reply
		if res.err != nil || len(res.items) != 1 || res.items[0].Line != i+1 {
			t.Fatalf("request %d: %+v", i+1, res)
		}
	}
	if len(commands()) != 1 {
		t.Fatal("duplicate server")
	}
}

func TestPoolExpiredBackoffBeforeCleanup(t *testing.T) {
	m, commands := poolFixture(t, "1", "1m", "")
	key := projectKey{"gopls", "one"}
	// Reproduce a timer that has fired but has not yet acquired the lock.
	old := &worker{phase: backoff, dir: "one", retryAt: time.Now().Add(-time.Second), failure: errDisconnected}
	m.workers[key] = old
	if len(m.Status()) != 0 {
		t.Fatal("expired failure still visible")
	}
	q := Query{Op: "diagnostics", Path: "one/a.go"}
	if _, err := m.Query(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	m.clearBackoff(key, old)
	if _, err := m.Query(t.Context(), q); err != nil || len(commands()) != 1 {
		t.Fatal("old cleanup removed the replacement", err)
	}
}

func TestPoolRetryAfterCrash(t *testing.T) {
	m, commands := poolFixture(t, "1", "1m", "")
	m.retryDelay = 100 * time.Millisecond
	q := Query{Op: "diagnostics", Path: "one/a.go"}
	if _, err := m.Query(t.Context(), q); err != nil {
		t.Fatal(err)
	}
	if err := commands()[0].Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitPool(t, m, func() bool { return len(m.Status()) == 0 })
	if _, err := m.Query(t.Context(), q); err != nil || len(commands()) != 2 {
		t.Fatal("failed to restart", err)
	}
}

func TestPoolEvictsUnusedBeforePending(t *testing.T) {
	m := New(t.TempDir(), direct)
	defer m.Close()
	m.limit = 2
	a, b, c := projectKey{"gopls", "a"}, projectKey{"gopls", "b"}, projectKey{"gopls", "c"}
	hot := &worker{phase: idle, jobs: make(chan *request, 1)}
	cold := &worker{phase: idle, jobs: make(chan *request, 1), idleSince: time.Now()}
	m.workers[a], m.workers[c] = hot, cold
	m.pending = []*request{{ctx: t.Context(), key: b}, {ctx: t.Context(), key: a}}
	m.schedule()
	if hot.phase != busy || cold.phase != stopping || len(m.pending) != 1 || m.pending[0].key != b {
		t.Fatal("evicted the requested server")
	}
}

func TestPoolOldestWaiterGetsSlot(t *testing.T) {
	m, commands := poolFixture(t, "1", "1m", "textDocument/diagnostic")
	fixture(t, m.root, "MixedCase/go.mod", "MixedCase/main.go")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first := asyncDiagnostics(ctx, m, "Example.java")
	waitPool(t, m, func() bool { _, err := os.Stat(filepath.Join(m.root, "blocked")); return err == nil })
	older := asyncDiagnostics(ctx, m, "MixedCase/main.go")
	waitPool(t, m, func() bool { s := m.Status(); return len(s) == 2 && s[0].Phase == "queued" && s[0].Root == "MixedCase" })
	var newer []<-chan error
	for range 4 {
		newer = append(newer, asyncDiagnostics(ctx, m, "Example.java"))
	}
	waitPool(t, m, func() bool { s := m.Status(); return len(s) == 2 && s[1].Queued == len(newer) })
	fixture(t, m.root, "release")
	for _, done := range append([]<-chan error{first, older}, newer...) {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if cmds := commands(); len(cmds) != 3 || filepath.Base(cmds[1].Dir) != "MixedCase" || cmds[2].Dir != m.root {
		t.Fatal("newer requests jumped the queue")
	}
}

func TestPoolBusyAndIdle(t *testing.T) {
	m, commands := poolFixture(t, "2", "1m", "textDocument/diagnostic")
	fixture(t, m.root, "MixedCase/go.mod", "MixedCase/main.go")
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	active := asyncDiagnostics(ctx, m, "Example.java")
	waitPool(t, m, func() bool { _, err := os.Stat(filepath.Join(m.root, "blocked")); return err == nil })
	for _, path := range []string{"one/a.go", "MixedCase/main.go"} {
		if err := <-asyncDiagnostics(ctx, m, path); err != nil {
			t.Fatal(err)
		}
	}
	if s := m.Status(); len(s) != 2 || s[0].Root != "MixedCase" || s[0].Phase != idle || s[1].Phase != busy {
		t.Fatal(s)
	}
	if cmds := commands(); len(cmds) != 3 || cmds[1].ProcessState == nil {
		t.Fatal("idle process not reaped")
	}
	fixture(t, m.root, "release")
	if err := <-active; err != nil {
		t.Fatal(err)
	}
}
