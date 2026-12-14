package tui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"axoncode/agent"

	"axoncode/app"
)

func TestQueuedWebInputPreservesInterruptedDraft(t *testing.T) {
	m := initModel()
	m.streaming = true
	m.pendingInputOriginal = "[Pasted text #1]"
	m.pastedTexts = map[int]string{1: "original input"}
	m.attachedImagePaths = []string{"draft.png"}
	m = mustModel(m.Update(app.Update{Kind: "queued", Queue: []string{"next question"}}))
	if m.pendingInputOriginal != "[Pasted text #1]" || m.pastedTexts[1] != "original input" {
		t.Fatal("queued input replaced the active turn's draft")
	}
	if len(m.attachedImagePaths) != 1 || len(m.queuedInput) != 1 || m.queuedInput[0] != "next question" {
		t.Fatal("queueing lost a draft attachment or the next question")
	}
}

func TestTerminalProjectsTurnSubmittedByAnotherAdapter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"answer\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	m := initModel()
	m.models.Flash = agent.ModelEntry{BaseURL: srv.URL, Model: "mock"}
	m.input.SetValue("unsent draft")
	attachTestService(t, &m, nil)
	w := app.Workspace{Service: m.service}
	if err := w.Submit(t.Context(), "external request"); err != nil {
		t.Fatal(err)
	}
	for {
		u, ok := m.updates.Next()
		if !ok {
			t.Fatal("stream closed without result")
		}
		m = mustModel(m.Update(u))
		if failure, ok := u.Event.Message.(agent.StreamErrMsg); ok {
			t.Fatal(failure.Err)
		}
		if _, done := u.Event.Message.(agent.StreamDoneMsg); done {
			break
		}
	}
	rendered := m.chatContent.String()
	if m.streaming || m.turn != nil || m.input.Value() != "unsent draft" || !strings.Contains(rendered, "external request") || !strings.Contains(rendered, "answer") {
		t.Fatalf("unexpected terminal view: %q draft: %q", rendered, m.input.Value())
	}
}
