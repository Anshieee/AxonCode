package agent

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"axoncode/workflow"
)

func TestWorkflowJournal_PersistReloadResume(t *testing.T) {
	home := t.TempDir()
	src := `export const meta={name:"j"}; export default async function main(){}`
	args := []byte(`{"v":"1"}`)

	// 第一次:新建,写两条结果。
	j1, cached, _ := loadWorkflowJournal(home, "j", src, args, "")
	if cached != 0 {
		t.Fatalf("全新应 cached=0, got %d", cached)
	}
	j1.Put(0, "r0")
	j1.Put(1, "r1")

	// 重载(模拟下次重跑):应 resume 出 2 条。
	j2, cached, _ := loadWorkflowJournal(home, "j", src, args, "")
	if cached != 2 {
		t.Fatalf("重载应 cached=2, got %d", cached)
	}
	if r, ok := j2.Get(1); !ok || r != "r1" {
		t.Fatalf("Get(1) = %q,%v", r, ok)
	}

	// 脚本变了 → 旧 journal 作废,从头来。
	j3, cached, _ := loadWorkflowJournal(home, "j", src+"// changed", args, "")
	if cached != 0 {
		t.Fatalf("脚本变更应 cached=0(作废), got %d", cached)
	}
	if _, ok := j3.Get(0); ok {
		t.Fatal("脚本变更后不应命中旧缓存")
	}
}

func TestWorkflowJournal_InterruptedParallelCanResume(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	script := &workflow.Script{Name: "interrupted-parallel", Source: `export default async function main() {
  const first = await agent("first");
  const second = await parallel([() => agent("second")]);
  return JSON.stringify([first, second[0]]);
}`}
	journal, _, persisted := openWorkflowJournal(script, nil, "")
	if !persisted {
		t.Fatal("journal was not persisted")
	}
	journal.Put(0, "saved")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	emitText := func(string) { cancel() }
	emitEvent := func(Event) {}
	got, err := runWorkflowWithProgress(ctx, ModelConfig{}, AgentMode_Auto, t.TempDir(), "", script, nil, emitText, emitEvent)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %q, %v; want context.Canceled", got, err)
	}
	reloaded, count, persisted := openWorkflowJournal(script, nil, "")
	if !persisted || count != 1 {
		t.Fatalf("journal after cancellation: persisted=%v, count=%d", persisted, count)
	}
	if value, ok := reloaded.Get(0); !ok || value != "saved" {
		t.Fatalf("saved checkpoint = %q, %v", value, ok)
	}
	var calls int
	got, err = workflow.Run(context.Background(), script, workflow.RunOptions{
		Results: reloaded,
		Executor: workflow.ExecutorFunc(func(_ context.Context, call workflow.AgentCall) (string, error) {
			calls++
			return "resumed:" + call.Prompt, nil
		}),
	})
	if err != nil || got != `["saved","resumed:second"]` || calls != 1 {
		t.Fatalf("resumed Run = %q, %v, calls=%d", got, err, calls)
	}
}

func TestWorkflowJournal_CancelRunningParallelAndResume(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AXONCODE_LSP", "off")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var calls atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			stop()
			<-release
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"finished"},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer func() { close(release); srv.Close() }()
	cfg := ModelConfig{Flash: ModelEntry{BaseURL: srv.URL, Model: "test", ContextWindow: 20000, MaxTokens: 1024}}
	script := &workflow.Script{Name: "running-parallel", Source: `export default async function main() {
  const first = await agent("first");
  const second = await parallel([() => agent("second")]);
  return JSON.stringify([first, second[0]]);
}`}
	got, err := runWorkflowWithProgress(ctx, cfg, AgentMode_Auto, t.TempDir(), "", script, nil, func(string) {}, func(Event) {})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run = %q, %v; want context.Canceled", got, err)
	}
	journal, count, persisted := openWorkflowJournal(script, nil, "")
	if !persisted || count != 1 {
		t.Fatalf("journal after cancellation: persisted=%v, count=%d", persisted, count)
	}
	if value, ok := journal.Get(0); !ok || value != "finished" {
		t.Fatalf("completed checkpoint = %q, %v", value, ok)
	}
	resumeCalls := 0
	got, err = workflow.Run(context.Background(), script, workflow.RunOptions{
		Results: journal,
		Executor: workflow.ExecutorFunc(func(_ context.Context, call workflow.AgentCall) (string, error) {
			resumeCalls++
			return "resumed:" + call.Prompt, nil
		}),
	})
	if err != nil || got != `["finished","resumed:second"]` || resumeCalls != 1 {
		t.Fatalf("resumed Run = %q, %v, calls=%d", got, err, resumeCalls)
	}
}

func TestWorkflowJournal_DiscardAndArgsIsolation(t *testing.T) {
	home := t.TempDir()
	src := `export const meta={name:"j"};`

	jA, _, _ := loadWorkflowJournal(home, "j", src, []byte(`{"a":1}`), "")
	jA.Put(0, "ra")
	jB, cached, _ := loadWorkflowJournal(home, "j", src, []byte(`{"a":2}`), "") // 不同 args → 独立 journal
	if cached != 0 {
		t.Fatalf("不同 args 应独立(cached=0), got %d", cached)
	}
	_ = jB

	// Discard 后文件应消失,重载 cached=0。
	jA.Discard()
	if _, err := os.Stat(jA.path); !os.IsNotExist(err) {
		t.Fatalf("Discard 后 journal 文件应被删:%v", err)
	}
	jA2, cached, _ := loadWorkflowJournal(home, "j", src, []byte(`{"a":1}`), "")
	if cached != 0 {
		t.Fatalf("Discard 后重载应 cached=0, got %d", cached)
	}
	// journal 应落在 ~/.axoncode/workflows/.journal/ 下
	if filepath.Dir(jA2.path) != filepath.Join(home, ".axoncode", "workflows", ".journal") {
		t.Fatalf("journal 路径不对: %s", jA2.path)
	}
}
