package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"axoncode/agent"
	"axoncode/config"
	"axoncode/runner"
	"axoncode/skill"
	"axoncode/workflow"
)

func goalServer(t *testing.T, answers ...string) (string, *atomic.Int32) {
	t.Helper()
	n := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(n.Add(1)) - 1
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", answers[min(i, len(answers)-1)])
	}))
	t.Cleanup(server.Close)
	return server.URL, n
}

func TestGoalRetriesOnceAndRestores(t *testing.T) {
	url, calls := goalServer(t, "no", "no", "PASS")
	s := testService(t, url)
	s.state.Mode = agent.AgentMode_Review
	w := Workspace{Service: s}
	if err := w.Submit(t.Context(), "/goal --retry PASS | answer"); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s)
	if got := s.Snapshot(); got.Status != "failed" || got.Attempt != 2 || got.Goal != "answer" || got.Verdict == "" || calls.Load() != 2 {
		t.Fatalf("unexpected verdict %+v", got.Task)
	}
	s.Close()
	next := New(s.cfg, true, true)
	defer next.Close()
	resumed := Workspace{Service: next}
	if err := resumed.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, next)
	if got := next.Snapshot(); got.Mode != agent.AgentMode_Review || got.Status != "done" || got.Attempt != 3 || got.Required != "PASS" || got.Goal != "answer" || calls.Load() != 3 {
		t.Fatalf("resume %+v", got.Task)
	}
	if resumed.Resume(t.Context()) == nil {
		t.Fatal("completed task resumed")
	}
}

func TestGoalDoesNotReplayToolsOrCancellation(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		s := testService(t, "")
		turn := &runner.Turn{}
		s.state.Turn = turn
		s.state.Required = "PASS"
		s.current.Retry = true
		s.turnCtx = t.Context()
		var terminal agent.Event = agent.StreamDoneMsg{}
		if cancel {
			terminal = agent.StreamErrMsg{Err: context.Canceled}
		} else {
			s.accept(turn, runner.Event{Message: agent.ToolCallStartMsg{Name: "Write"}})
		}
		s.accept(turn, runner.Event{Message: terminal})
		if s.Active() != nil || len(s.queue) != 0 || s.Snapshot().Status == "done" {
			t.Fatal("unsafe automatic replay or false success")
		}
	}
}

func TestFailedPlanFailsAcceptance(t *testing.T) {
	s := testService(t, "")
	turn := &runner.Turn{}
	s.state.Turn = turn
	s.accept(turn, runner.Event{Message: agent.PlanCreatedMsg{Plans: []agent.PlanItem{{ID: "build", Status: agent.PlanStatusFailed}}}})
	s.accept(turn, runner.Event{Message: agent.StreamDoneMsg{}})
	if st := s.Snapshot(); st.Status != "failed" || !strings.Contains(st.Verdict, "build") {
		t.Fatalf("%+v", st.Task)
	}
}

func TestIndependentChildren(t *testing.T) {
	s := testService(t, "")
	turn := &runner.Turn{}
	s.state.Turn = turn
	defer func() { s.state.Turn = nil }()
	a, finishA := s.StartChild(t.Context(), "1", "mock")
	b, finishB := s.StartChild(t.Context(), "1", "mock")
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.CancelChild(1) == nil {
				accepted.Add(1)
			}
			s.Snapshot()
		}()
	}
	wg.Wait()
	if accepted.Load() != 1 || !errors.Is(a.Err(), context.Canceled) || b.Err() != nil {
		t.Fatal("cancellation not scoped to one child")
	}
	finishA(a.Err())
	finishB(nil)
	if s.CancelChild(2) == nil || s.Snapshot().Children[0].Status != "interrupted" || s.Snapshot().Children[1].Status != "done" {
		t.Fatal("incorrect terminal child state")
	}
}

func TestSkillCatalogRefresh(t *testing.T) {
	s := testService(t, "")
	root, err := skill.InstalledDir()
	if err != nil {
		t.Fatal(err)
	}
	api := Skills{loader: skill.New(nil, []string{root}), owner: s}
	source := filepath.Join(t.TempDir(), "demo-axon")
	if err := os.Mkdir(source, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "SKILL.md"), []byte("---\nname: demo-axon\ndescription: temporary skill\n---\nbody"), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := api.Install(source)
	if err != nil || !strings.Contains(s.cfg.SkillCatalog, "demo-axon") {
		t.Fatalf("catalog missing: %v", err)
	}
	if err := api.Delete(name); err != nil || strings.Contains(s.cfg.SkillCatalog, "demo-axon") {
		t.Fatalf("stale catalog: %v", err)
	}
}

func TestLiveGoal(t *testing.T) {
	if os.Getenv("AXON_LIVE_GOAL") != "1" {
		t.Skip("set AXON_LIVE_GOAL=1 to use the configured model")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal("model configuration unavailable")
	}
	entry := agent.ModelEntry(cfg.Flash)
	if entry.Model == "" {
		entry = agent.ModelEntry(cfg.Pro)
	}
	entry.MaxTokens = 256
	s := testService(t, entry.BaseURL)
	t.Chdir(s.cfg.Workspace)
	s.cfg.Models.Flash = entry
	s.state.Mode = agent.AgentMode_Plan
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	sub := s.Subscribe()
	defer sub.Close()
	_, err = s.Send(ctx, Input{Text: "Do not call any tools. Reply only with AXON_OK", Required: "AXON_OK"})
	if err != nil {
		t.Fatal("cannot start turn")
	}
	for {
		u, ok := sub.Next()
		if !ok {
			t.Fatal("missing result")
		}
		switch msg := u.Event.Message.(type) {
		case agent.RetryNoticeMsg:
			reason := "connection"
			if strings.HasPrefix(msg.Reason, "HTTP ") && len(msg.Reason) >= 8 {
				reason = msg.Reason[:8]
			}
			t.Logf("retry %d: %s", msg.Attempt, reason)
		case agent.StreamDoneMsg:
			if s.Snapshot().Status != "done" {
				t.Fatal("not accepted")
			}
			return
		case agent.StreamErrMsg:
			t.Fatalf("live turn failed (timeout: %v)", ctx.Err() != nil)
		}
	}
}

func TestNoResumeKeepsCleanStartup(t *testing.T) {
	s := testService(t, "")
	s.state.Task = Task{Goal: "old", Status: "done"}
	s.saveTask()
	s.state = State{Pending: true}
	w := Workspace{Service: s}
	if w.Resume(t.Context()) == nil || !s.Snapshot().Pending {
		t.Fatal("resume switched to a completed conversation")
	}
}

func TestWorkflowChildCancellation(t *testing.T) {
	started := make(chan struct{})
	disconnected := make(chan struct{})
	var once sync.Once
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		once.Do(func() {
			close(started)
			select {
			case <-r.Context().Done():
				close(disconnected)
			case <-ctx.Done():
			}
		})
	}))
	t.Cleanup(srv.Close)
	s := testService(t, srv.URL)
	script := &workflow.Script{Name: "child-cancel", Source: "export default async function main(args){return await agent('wait')}"}
	if _, err := s.Send(ctx, Input{Text: "/workflow child-cancel", Workflow: script}); err != nil {
		t.Fatal(err)
	}
	// QuickJS may compile WASM on the first run. Its startup watchdog must
	// never cancel the parent turn and accidentally satisfy this test.
	select {
	case <-started:
	case <-time.After(time.Minute):
		t.Fatalf("no child request; task: %+v", s.Snapshot().Task)
	}
	st := s.Snapshot()
	if len(st.Children) != 1 || st.Children[0].Status != "running" {
		t.Fatalf("missing child %+v", st.Task)
	}
	if err := s.CancelChild(st.Children[0].ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("canceling the child did not interrupt its HTTP request")
	}
	waitIdle(t, s)
	if got := s.Snapshot(); len(got.Children) != 1 || got.Children[0].Status != "interrupted" || got.Status == "done" {
		t.Fatalf("cancel lost %+v", got.Task)
	}
}

func TestExecGoalOnlyWritesAcceptedAnswer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(t.TempDir())
	url, n := goalServer(t, "rejected", "ok PASS")
	models := agent.ModelConfig{Flash: agent.ModelEntry{BaseURL: url, Model: "mock"}}
	var output strings.Builder
	err := Execute(t.Context(), models, "/goal --retry PASS | validate", func(token string) { output.WriteString(token) })
	if err != nil || n.Load() != 2 || output.String() != "ok PASS" {
		t.Fatalf("exec result %q, %v", output.String(), err)
	}
}
