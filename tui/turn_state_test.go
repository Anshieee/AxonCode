package tui

import (
	"os"
	"path/filepath"
	"testing"

	"axoncode/agent"
	"axoncode/session"
)

func TestManualCompressionKeepsHistoryWhenSummaryCannotBeSaved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m := initModel()
	sess, err := session.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(sess.RootDir(), "summary"), 0700); err != nil {
		t.Fatal(err)
	}
	m.session = sess
	m.history = []agent.ChatMessage{{Role: "user", Content: "original"}}
	m.compacting, m.compactingFG = true, true
	m = mustModel(m.Update(compressionResultMsg{manual: true, summary: "new", cutIdx: 1}))
	if m.compacting || m.compactingFG || m.summary != "" || len(m.history) != 1 {
		t.Fatal("failed save changed the conversation or left input blocked")
	}
}

func TestQueuedWebInputPreservesInterruptedDraft(t *testing.T) {
	m := initModel()
	m.streaming = true
	m.pendingInputOriginal = "[Pasted text #1]"
	m.pastedTexts = map[int]string{1: "original input"}
	m.attachedImagePaths = []string{"draft.png"}
	m = mustModel(m.Update(webInputMsg{text: "next question"}))
	if m.pendingInputOriginal != "[Pasted text #1]" || m.pastedTexts[1] != "original input" {
		t.Fatal("queued input replaced the active turn's draft")
	}
	if len(m.attachedImagePaths) != 1 || len(m.queuedInput) != 1 || m.queuedInput[0] != "next question" {
		t.Fatal("queueing lost a draft attachment or the next question")
	}
}

func TestWebCompactionExcludesStreamingAndSessionChanges(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m := initModel()
	sess, err := session.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m.session = sess
	m.models.Pro.Model = "test"
	m.streaming = true
	next, cmd := m.Update(webCompactMsg{})
	if cmd != nil || next.(model).compacting {
		t.Fatal("started compression during a live turn")
	}
	m.streaming = false
	m = mustModel(m.Update(webCompactMsg{}))
	if !m.compactingFG {
		t.Fatal("idle compression did not start")
	}
	m = mustModel(m.Update(webNewSessionMsg{}))
	if !sess.OnDefaultConversation() {
		t.Fatal("changed the storage target during compression")
	}
}
