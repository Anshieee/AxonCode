package tui

import (
	"strings"
	"testing"

	"axoncode/internal/lsptest"
)

func TestLSPSlashMenu(t *testing.T) {
	lsptest.MenuHome(t)
	m := model{width: 80, height: 24}
	if !isExactSlashCommand("/lsp") {
		t.Fatal("missing slash command")
	}
	m.handleSlashCommand("/lsp")
	if m.lspMenu == nil || !strings.Contains(m.lspBlock(), "clangd") {
		t.Fatal("menu did not open")
	}
	for _, key := range []string{"enter", "enter", "enter", "esc", "esc"} {
		next, cmd := m.lspKey(key)
		if cmd != nil {
			t.Fatal("default confirmation should cancel")
		}
		m = next.(model)
	}
	if m.lspMenu != nil {
		t.Fatal("menu still open")
	}
}

func TestLSPResultRefresh(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		lsptest.MenuHome(t)
		m := model{width: 80, height: 24}
		m.handleSlashCommand("/lsp")
		for _, key := range []string{"enter", "enter", "down"} {
			next, _ := m.lspKey(key)
			m = next.(model)
		}
		next, cmd := m.lspKey("enter")
		m = next.(model)
		if cmd == nil || m.lspCancel == nil {
			t.Fatal("operation did not start")
		}
		if cancel {
			next, _ = m.lspKey("esc")
			m = next.(model)
		}
		next, _ = m.Update(cmd())
		m = next.(model)
		if m.lspCancel != nil || strings.Contains(m.lspBlock(), "已固定") == cancel {
			t.Fatal(m.lspBlock())
		}
		want := "已完成"
		if cancel {
			want = "已取消"
		}
		if !strings.Contains(m.lspBlock(), want) {
			t.Fatal(m.lspBlock())
		}
	}
}

func TestLSPPageKeys(t *testing.T) {
	lsptest.MenuHome(t)
	m := model{width: 48, height: 15}
	m.handleSlashCommand("/lsp")
	m.lspResult = strings.Repeat("line\n", 20)
	for _, key := range []string{"pgdown", "pgup", "pagedown", "pageup"} {
		next, _ := m.lspKey(key)
		m = next.(model)
		if (m.lspOffset > 0) != strings.HasSuffix(key, "down") {
			t.Fatal(key, m.lspOffset)
		}
	}
}
