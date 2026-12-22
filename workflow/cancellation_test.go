package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

type cancelOnGetStore struct {
	*memStore
	cancel context.CancelFunc
}

func (s *cancelOnGetStore) Get(seq int) (string, bool) {
	s.cancel()
	return s.memStore.Get(seq)
}

func TestRunParentCancellation(t *testing.T) {
	cases := []struct {
		name   string
		source string
	}{
		{"parallel", `return JSON.stringify(await parallel([() => agent("cancel")]));`},
		{"mixed parallel", `return JSON.stringify(await parallel([() => agent("cancel"), () => "value"]));`},
		{"pipeline", `return JSON.stringify(await pipeline(["cancel"], (v) => agent(v)));`},
		{"caught", `try { await agent("cancel"); } catch (_) {} return "caught";`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			exec := ExecutorFunc(func(ctx context.Context, call AgentCall) (string, error) {
				cancel()
				return "", ctx.Err()
			})
			script := &Script{Name: tc.name, Source: `export default async function main() {` + tc.source + `}`}
			got, err := Run(ctx, script, RunOptions{Executor: exec})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Run = %q, %v; want context.Canceled", got, err)
			}
		})
	}
}

func TestRunDeadlineAndCachedResults(t *testing.T) {
	t.Run("deadline during parallel", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		exec := ExecutorFunc(func(ctx context.Context, call AgentCall) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		})
		script := &Script{Name: "deadline", Source: `export default async function main() { return await parallel([() => agent("wait")]); }`}
		got, err := Run(ctx, script, RunOptions{Executor: exec})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run = %q, %v; want context.DeadlineExceeded", got, err)
		}
	})

	t.Run("already canceled with cached result", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		store := newMemStore()
		store.Put(0, "cached")
		exec := ExecutorFunc(func(context.Context, AgentCall) (string, error) {
			t.Fatal("canceled workflow must not execute agent")
			return "", nil
		})
		script := &Script{Name: "cached", Source: `export default async function main() { return await agent("cached"); }`}
		got, err := Run(ctx, script, RunOptions{Executor: exec, Results: store})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run = %q, %v; want context.Canceled", got, err)
		}
	})

	for _, tc := range []struct {
		name   string
		source string
	}{
		{"single", `return await agent("cached");`},
		{"parallel", `return await parallel([() => agent("cached")]);`},
	} {
		t.Run("canceled during cache hit/"+tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			store := &cancelOnGetStore{memStore: newMemStore(), cancel: cancel}
			store.Put(0, "cached")
			var calls atomic.Int32
			exec := ExecutorFunc(func(context.Context, AgentCall) (string, error) {
				calls.Add(1)
				return "", fmt.Errorf("cached agent executed")
			})
			script := &Script{Name: tc.name, Source: `export default async function main() {` + tc.source + `}`}
			got, err := Run(ctx, script, RunOptions{Executor: exec, Results: store})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Run = %q, %v; want context.Canceled", got, err)
			}
			if calls.Load() != 0 {
				t.Fatalf("cached agent executed %d times", calls.Load())
			}
			if value, ok := store.memStore.Get(0); !ok || value != "cached" {
				t.Fatalf("cached checkpoint = %q, %v", value, ok)
			}
		})
	}
}

func TestRunCancellationPreservesCompletedResults(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store := newMemStore()
	script := &Script{Name: "resume", Source: `export default async function main() {
  const first = await agent("first");
  const rest = await parallel([() => agent("second")]);
  return JSON.stringify([first, rest[0]]);
}`}
	exec := ExecutorFunc(func(ctx context.Context, call AgentCall) (string, error) {
		if call.Prompt == "second" {
			cancel()
			return "", ctx.Err()
		}
		return "done:" + call.Prompt, nil
	})
	got, err := Run(ctx, script, RunOptions{Executor: exec, Results: store})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("first Run = %q, %v; want context.Canceled", got, err)
	}
	if value, ok := store.Get(0); !ok || value != "done:first" {
		t.Fatalf("completed checkpoint = %q, %v", value, ok)
	}
	var calls atomic.Int32
	resume := ExecutorFunc(func(ctx context.Context, call AgentCall) (string, error) {
		calls.Add(1)
		return "resumed:" + call.Prompt, nil
	})
	got, err = Run(context.Background(), script, RunOptions{Executor: resume, Results: store})
	if err != nil || got != `["done:first","resumed:second"]` || calls.Load() != 1 {
		t.Fatalf("resumed Run = %q, %v, calls %d", got, err, calls.Load())
	}
}

func TestRunParallelKeepsChildFailuresRecoverable(t *testing.T) {
	exec := ExecutorFunc(func(context.Context, AgentCall) (string, error) {
		return "", fmt.Errorf("child timeout: %w", context.DeadlineExceeded)
	})
	script := &Script{Name: "child-timeout", Source: `export default async function main() { return JSON.stringify(await parallel([() => agent("one")])); }`}
	got, err := Run(context.Background(), script, RunOptions{Executor: exec})
	if err != nil || got != `[null]` {
		t.Fatalf("Run = %q, %v; child-only timeout should be recoverable", got, err)
	}
}

func TestRunBatchCancellationWhileWaitingForCapacity(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	exec := ExecutorFunc(func(context.Context, AgentCall) (string, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return "late success", nil
	})
	store := newMemStore()
	payload, err := json.Marshal(AgentCall{Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan []batchResult, 1)
	go func() {
		done <- runBatch(ctx, 0, []string{string(payload), string(payload)}, RunOptions{
			Executor: exec, Results: store, MaxConcurrency: 1,
		})
	}()
	<-entered
	cancel()
	close(release)
	<-done
	if calls.Load() != 1 {
		t.Fatalf("executed %d agents; queued agent must not start", calls.Load())
	}
	if _, ok := store.Get(0); ok {
		t.Fatal("late result was cached after parent cancellation")
	}
	if _, ok := store.Get(1); ok {
		t.Fatal("queued result was cached after parent cancellation")
	}
}

func TestRunCancellationBeforeJournalCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	exec := ExecutorFunc(func(context.Context, AgentCall) (string, error) {
		cancel()
		return "late success", nil
	})
	store := newMemStore()
	script := &Script{Name: "late", Source: `export default async function main() { return await agent("one"); }`}
	got, err := Run(ctx, script, RunOptions{Executor: exec, Results: store})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %q, %v; want context.Canceled", got, err)
	}
	if _, ok := store.Get(0); ok {
		t.Fatal("late result was cached after cancellation")
	}
}
