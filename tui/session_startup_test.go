package tui

import (
	"os"
	"path/filepath"
	"testing"

	"axoncode/agent"
	"axoncode/app"
	"axoncode/session"
)

func TestStartupConversationCreationFailurePreservesDraftAndHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sess, err := session.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := []agent.ChatMessage{{Role: "user", Content: "old question"}}
	if err := sess.SaveGob("history.gob", old); err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(sess.RootDir(), "conversations")
	if err := os.WriteFile(blocker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m := buildBannerSampleModel(100, 30)
	m.pendingNewConv = true
	attachTestService(t, &m, sess)
	m, cmd := m.submitUserInput("new question")
	if cmd != nil || m.streaming || !m.pendingNewConv || sess.CurrentConversation() != "default" {
		t.Fatal("session creation failure must abort submission and leave the transition retryable")
	}
	if m.input.Value() != "new question" || len(m.history) != 0 {
		t.Fatalf("input = %q, history = %v", m.input.Value(), m.history)
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	m, cmd = m.submitUserInput(m.input.Value())
	if cmd == nil || m.pendingNewConv || sess.CurrentConversation() == "default" {
		t.Fatal("retry should submit into a new conversation")
	}
	m.service.Close()
	if err := sess.SwitchConversation("default"); err != nil {
		t.Fatal(err)
	}
	var restored []agent.ChatMessage
	if err := sess.LoadGob("history.gob", &restored); err != nil {
		t.Fatal(err)
	}
	if len(restored) != 1 || restored[0].Content != old[0].Content {
		t.Fatalf("old history changed: %v", restored)
	}
}

func TestStartupRestoresLegacyJSONLThroughSessionPicker(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ws := t.TempDir()
	t.Chdir(ws)
	sess, err := session.New(ws)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"role":"user","content":"legacy question"}
{"role":"assistant","content":"legacy answer"}
`
	if err := os.WriteFile(filepath.Join(sess.RootDir(), "2000-01-01.jsonl"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.NewConversation(); err != nil {
		t.Fatal(err)
	}
	if err := sess.Append("user", "another conversation"); err != nil {
		t.Fatal(err)
	}
	if err := sess.SwitchConversation("default"); err != nil {
		t.Fatal(err)
	}
	runtime, openErr := app.Open(agent.ModelConfig{})
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer runtime.Close()
	m := initialModel(agent.ModelConfig{}, false, "test", runtime, nil, "")
	if !m.pendingNewConv || len(m.history) != 0 {
		t.Fatal("legacy history should be preserved behind the clean startup screen")
	}
	m.openSessionListModal()
	for i, conv := range m.sessionConvs {
		if conv.ID == "default" {
			m.sessionListIdx = i
			m.submitSessionSwitch()
			if len(m.history) != 2 || m.history[0].Content != "legacy question" ||
				m.history[1].Content != "legacy answer" {
				t.Fatalf("restored history = %v", m.history)
			}
			return
		}
	}
	t.Fatal("legacy default conversation is missing from /sessions")
}

func TestRenameOnCleanStartupLeavesPreviousTitle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sess, err := session.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sess.SetConvTitle("old title")
	m := buildBannerSampleModel(100, 30)
	m.pendingNewConv = true
	attachTestService(t, &m, sess)
	m.handleSessionRenameCommand("/session-rename new title")
	if m.pendingNewConv || sess.CurrentConversation() == "default" || sess.ConvTitle() != "new title" {
		t.Fatal("rename should apply to the new conversation")
	}
	if err := sess.SwitchConversation("default"); err != nil {
		t.Fatal(err)
	}
	if title := sess.ConvTitle(); title != "old title" {
		t.Fatalf("old title changed to %q", title)
	}
}
