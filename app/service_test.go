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
	"testing"
	"time"

	"axoncode/agent"
	"axoncode/config"
	"axoncode/runner"
	"axoncode/session"
)

func testService(t *testing.T, url string) *Service {
	t.Helper()
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	wd := t.TempDir()
	mgr, err := session.New(wd)
	if err != nil {
		t.Fatal(err)
	}
	cfg := agent.ModelConfig{Flash: agent.ModelEntry{Model: "mock", BaseURL: url}}
	s := New(runner.Request{Session: mgr, Workspace: wd, Models: cfg, ForceRole: "flash"}, true, false)
	t.Cleanup(s.Close)
	return s
}

func waitIdle(t *testing.T, s *Service) {
	t.Helper()
	for until := time.Now().Add(5 * time.Second); time.Now().Before(until); {
		if st := s.Snapshot(); st.Turn == nil && !st.Compacting {
			return
		}
		time.Sleep(time.Millisecond * 5)
	}
	t.Fatal("service stayed busy")
}

func TestQueueWithoutRendererAndRestore(t *testing.T) {
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hello\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	s := testService(t, srv.URL)
	idle := s.Subscribe()
	defer idle.Close()
	detached := s.Subscribe()
	ctx, cancel := context.WithCancel(t.Context())
	for _, text := range []string{"one", "dropped", "two"} {
		c := t.Context()
		if text == "dropped" {
			c = ctx
		}
		if _, err := s.Send(c, Input{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	detached.Close()
	cancel()
	if err := s.Compact(); !errors.Is(err, runner.ErrBusy) {
		t.Fatalf("compact during turn: %v", err)
	}
	if err := s.NewSession(); !errors.Is(err, runner.ErrBusy) {
		t.Fatalf("new session during turn: %v", err)
	}
	close(gate)
	waitIdle(t, s)
	st := s.Snapshot()
	if len(st.History) != 4 || st.History[0].Content != "one" || st.History[2].Content != "two" || st.History[3].Content != "hello" {
		t.Fatalf("history: %#v", st.History)
	}
	if st.Goal != "two" || st.Status != "done" {
		t.Fatalf("task: %+v", st.Task)
	}
	s.Close()
	var starts []string
	for {
		u, ok := idle.Next()
		if !ok {
			break
		}
		if u.Kind == "started" {
			starts = append(starts, u.Input.Text)
		}
	}
	if len(starts) != 2 || starts[0] != "one" || starts[1] != "two" {
		t.Fatal(starts)
	}
	mgr, err := session.New(s.cfg.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	restored := New(runner.Request{Session: mgr}, true, true)
	defer restored.Close()
	if err := restored.Switch("default"); err != nil {
		t.Fatal(err)
	}
	after := restored.Snapshot()
	if len(after.History) != 4 || after.Goal != "two" || after.Status != "done" {
		t.Fatalf("restore: %+v", after)
	}
}

func TestCompactionProtectsStorageAndSession(t *testing.T) {
	s := testService(t, "")
	mgr := s.cfg.Session
	s.state.History = []agent.ChatMessage{{Role: "user", Content: "original"}}
	if err := mgr.SaveGob("history.gob", s.state.History); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(mgr.RootDir(), "summary"), 0700); err != nil {
		t.Fatal(err)
	}
	s.state.Compacting = true
	if !errors.Is(s.NewSession(), runner.ErrBusy) || !mgr.OnDefaultConversation() {
		t.Fatal("changed target during compression")
	}
	if err := s.checkpoint("new", 1); err == nil {
		t.Fatal("expected summary failure")
	}
	h, _ := runner.LoadHistory(mgr)
	if len(h) != 1 || len(s.state.History) != 1 || s.state.Summary != "" {
		t.Fatal("lost history")
	}
}

func TestTaskRecoveryAndShadowInvalidation(t *testing.T) {
	s := testService(t, "")
	s.generation = 3
	s.shadowPct = 45
	turn := &runner.Turn{}
	s.state.Turn = turn
	s.state.Task = Task{Status: "running", Goal: "test"}
	s.accept(turn, runner.Event{Message: agent.CompactedMsg{Summary: "summary"}})
	if s.generation != 4 || s.shadowPct != 0 {
		t.Fatal("stale shadow still valid")
	}
	s.accept(turn, runner.Event{Message: agent.PlanCreatedMsg{Kind: "workflow", Plans: []agent.PlanItem{{ID: "1"}, {ID: "2", Status: agent.PlanStatusRunning}}}})
	s.accept(turn, runner.Event{Message: agent.TaskStatusMsg{ID: "1", Status: agent.PlanStatusDone, Summary: "passed"}})
	s.state.Turn = nil
	if err := s.Switch("default"); err != nil {
		t.Fatal(err)
	}
	st := s.Snapshot()
	if st.Status != "interrupted" || len(st.Plan) != 2 || st.Plan[0].Summary != "passed" || st.Plan[1].Status != agent.PlanStatusBlocked {
		t.Fatalf("task %+v", st.Task)
	}
}

func TestSessionAndControlValidation(t *testing.T) {
	s := testService(t, "")
	if s.Switch("..") == nil || s.Rename("../unknown", "bad") == nil || s.Delete("missing") == nil {
		t.Fatal("unknown conversation accepted")
	}
	if s.SetControl("mode", "invalid") == nil || s.SetControl("sandbox", "invalid") == nil {
		t.Fatal("bad settings accepted")
	}
	if err := s.SetControl("mode", string(agent.AgentMode_Review)); err != nil || s.Snapshot().Mode != agent.AgentMode_Review {
		t.Fatal("mode not updated")
	}
}

func TestLateSubscriberReceivesPendingApproval(t *testing.T) {
	s := testService(t, "")
	turn := &runner.Turn{}
	s.state.Turn = turn
	defer func() { s.state.Turn = nil }()
	event := runner.Event{Message: agent.ToolCallStartMsg{Name: "Read"}, RequestID: 8}
	s.accept(turn, event)
	sub := s.Subscribe()
	defer sub.Close()
	initial, _ := sub.Next()
	pending, _ := sub.Next()
	if initial.State.Turn != turn || pending.Event.RequestID != 8 {
		t.Fatal("approval was lost on attach")
	}
	event.Resolved = true
	s.accept(turn, event)
	if s.waiting != nil {
		t.Fatal("stale approval on reattach")
	}
}

func TestReasoningUpdatesNextRequest(t *testing.T) {
	s := testService(t, "")
	if err := config.Save(&config.Config{Flash: config.ModelEntry{Model: "mock"}}); err != nil {
		t.Fatal(err)
	}
	models, err := s.SetReasoning("flash", "effort", "high")
	if err != nil || s.cfg.Models.Flash.ReasoningEffort != "high" || models.Flash.ReasoningEffort != "high" {
		t.Fatal(err)
	}
	restored, err := config.Load()
	if err != nil || restored.Flash.ReasoningEffort != "high" {
		t.Fatal("configuration was not saved")
	}
}

func TestSaveModelsRejectsBrokenProviderArchive(t *testing.T) {
	s := testService(t, "")
	path, err := config.ProviderPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	const broken = "original: ["
	if err := os.WriteFile(path, []byte(broken), 0600); err != nil {
		t.Fatal(err)
	}
	models, err := s.SaveModels(&config.Config{Flash: config.ModelEntry{Model: "replacement"}}, "new", "original")
	if err == nil || models.Flash.Model != "mock" {
		t.Fatal("archive failure should not activate new models")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != broken {
		t.Fatal("archive was overwritten")
	}
}

func TestSaveModelsArchiveCommittedBeforeModelSaveFailure(t *testing.T) {
	s := testService(t, "")
	if err := config.SaveProvider("old", &config.Config{Flash: config.ModelEntry{Model: "old"}}); err != nil {
		t.Fatal(err)
	}
	// A directory at the model path reliably prevents writing on Windows and Unix.
	path, err := config.Path()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Flash: config.ModelEntry{Model: "replacement"}}
	models, err := s.SaveModels(cfg, "new", "old")
	if err == nil || !strings.Contains(err.Error(), "供应商已存档") || models.Flash.Model != "mock" || s.cfg.Models.Flash.Model != "mock" {
		t.Fatal("expected a partial-save error and unchanged active models")
	}
	ps, err := config.LoadProviders()
	if err != nil || len(ps) != 1 || ps["new"] != *cfg {
		t.Fatal("expected the complete rename to remain committed")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	models, err = s.SaveModels(cfg, "new", "old")
	if err != nil || models.Flash.Model != "replacement" {
		t.Fatal("retry did not activate the saved provider")
	}
}
