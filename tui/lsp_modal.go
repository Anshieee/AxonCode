package tui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type lspFinished string

func (m model) lspKey(key string) (tea.Model, tea.Cmd) {
	p := m.lspMenu
	if m.lspCancel != nil {
		if key == "esc" || key == "ctrl+c" {
			m.lspCancel()
			m.lspResult = "正在取消…"
		}
		return m, nil
	}
	if key == "pgdown" || key == "pgup" || key == "pagedown" || key == "pageup" {
		info, limit := m.lspInfo()
		delta := limit
		if key == "pgup" || key == "pageup" {
			delta = -delta
		}
		m.lspOffset = max(0, min(len(info)-limit, m.lspOffset+delta))
		return m, nil
	}
	m.lspOffset = 0
	m.lspResult = ""
	switch key {
	case "esc", "ctrl+c":
		if p.Back() {
			m.lspMenu = nil
		}
	case "j", "down":
		p.Index = (p.Index + 1) % len(p.Rows)
	case "k", "up":
		p.Index = (p.Index + len(p.Rows) - 1) % len(p.Rows)
	case "enter":
		if run := p.Enter(); run != nil {
			ctx, cancel := context.WithCancel(context.Background())
			m.lspCancel = cancel
			m.lspResult = "正在执行…  Esc 取消"
			return m, func() tea.Msg { return lspFinished(run(ctx)) }
		}
	}
	return m, nil
}

func (m model) lspInfo() ([]string, int) {
	detail := m.lspMenu.Detail
	if m.lspResult != "" {
		detail = m.lspResult
	}
	if detail == "" {
		return nil, 0
	}
	width := max(12, min(88, m.width-8))
	return strings.Split(ansi.Hardwrap(detail, width, false), "\n"), max(1, m.height-11)
}

func (m model) lspBlock() string {
	p := m.lspMenu
	width := max(12, min(88, m.width-8))
	accent := lipgloss.NewStyle().Foreground(accentColor).Bold(true)
	lines := []string{accent.Render(ansi.Truncate(p.Title, width, "…")), ""}
	if info, limit := m.lspInfo(); len(info) > 0 {
		offset := max(0, min(len(info)-limit, m.lspOffset))
		lines = append(lines, info[offset:min(offset+limit, len(info))]...)
		if len(info) > limit {
			lines = append(lines, "PgUp/PgDn 翻页")
		}
		lines = append(lines, "")
	}
	if m.lspCancel == nil {
		start, end := paletteWindow(len(p.Rows), p.Index, max(1, m.height-len(lines)-6))
		for i := start; i < end; i++ {
			row := ansi.Truncate(p.Rows[i], width-2, "…")
			if i == p.Index {
				row = accent.Render("› " + row)
			} else {
				row = "  " + row
			}
			lines = append(lines, row)
		}
		lines = append(lines, "", ansi.Truncate("↑↓ 选择   Enter 确定   Esc 返回", width, "…"))
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(accentColor).Padding(0, 1).Width(width + 4).Render(strings.Join(lines, "\n"))
}
