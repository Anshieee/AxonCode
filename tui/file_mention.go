package tui

import (
	"axoncode/app"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// @ 文件提及功能:输入框里打 "@" 触发文件选择器,选中后插入 "@相对路径",
// 提交时 buildUserMessage 把它解析成可被 Read 工具读取的路径(设计 B —— 不内联文件内容,
// 交给模型按需调 Read,跟图片占位符 → 路径 → img_ocr 的范式一致)。

const (
	fileMentionCacheCap = 5000 // 缓存的最大文件数,防止超大仓库把内存/遍历拖垮
	fileMentionMaxRows  = 10   // 选择器一次最多展示几行候选
)

var listWorkspaceFiles = app.ListWorkspaceFiles
var resolveFileMentions = app.ResolveFileMentions

// fileMentionContext 从光标位置往回扫,定位当前正在输入的 "@提及"。
// row/col 是 textarea 的光标行列(textarea.Line()/Column())。
// 返回:@ 的 rune 下标 start、光标 rune 偏移 end、@ 与光标之间的 query、是否处于提及态。
// 触发条件:@ 必须位于行首或紧跟空白(避免把 user@host 这类邮箱误判),且 @ 到光标间无空白。
func fileMentionContext(value string, row, col int) (start, end int, query string, active bool) {
	lines := strings.Split(value, "\n")
	if row < 0 || row >= len(lines) {
		return 0, 0, "", false
	}
	off := 0
	for i := range row {
		off += len([]rune(lines[i])) + 1 // +1 为换行符
	}
	off += col
	runes := []rune(value)
	if off > len(runes) {
		off = len(runes)
	}
	for i := off - 1; i >= 0; i-- {
		r := runes[i]
		if r == '@' {
			if i == 0 || isWhitespaceLike(runes[i-1]) {
				return i, off, string(runes[i+1 : off]), true
			}
			return 0, 0, "", false
		}
		if isWhitespaceLike(r) {
			return 0, 0, "", false
		}
	}
	return 0, 0, "", false
}

// filterWorkspaceFiles 按 query 过滤候选:basename / 路径前缀优先,其次子串。组内保持原(按时间)序。
func filterWorkspaceFiles(query string, files []string, limit int) []string {
	q := strings.ToLower(query)
	var pref, sub []string
	for _, f := range files {
		lf := strings.ToLower(f)
		if q == "" || strings.HasPrefix(lf, q) || strings.HasPrefix(strings.ToLower(filepath.Base(f)), q) {
			pref = append(pref, f)
		} else if strings.Contains(lf, q) {
			sub = append(sub, f)
		}
	}
	out := append(pref, sub...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// === 选择器渲染(对齐 palette.go 的 renderCommandPalette 视觉)===

// renderFileMentionPalette 把候选路径渲染成多行字符串，每行精确 width 列。
func renderFileMentionPalette(matches []string, selIdx, width int) string {
	return renderFileMentionPaletteMax(matches, selIdx, width, fileMentionMaxRows+1)
}

// renderFileMentionPaletteMax 带可视行数上限渲染 @ 文件选择器（对齐命令 palette 视觉）。
func renderFileMentionPaletteMax(matches []string, selIdx, width, maxRows int) string {
	if len(matches) == 0 || width <= 0 || maxRows <= 0 {
		return ""
	}
	showHeader := maxRows >= 2
	listBudget := maxRows
	if showHeader {
		listBudget = maxRows - 1
	}
	start, end := paletteWindow(len(matches), selIdx, listBudget)
	visible := matches[start:end]

	var rows []string
	if showHeader {
		label := "@"
		if len(matches) > len(visible) {
			label = "@  " + itoa(selIdx+1) + "/" + itoa(len(matches))
		}
		rows = append(rows, renderPaletteHeader(label, width))
	}

	selMarker := lipgloss.NewStyle().Foreground(highlightColor).Background(selBgColor).Bold(true).Render("▸ ")
	selPathSt := lipgloss.NewStyle().Foreground(selFgColor).Background(selBgColor).Bold(true)
	selPadSt := lipgloss.NewStyle().Background(selBgColor)
	pathBudget := width - 2
	if pathBudget < 1 {
		pathBudget = 1
	}

	for offset, p := range visible {
		i := start + offset
		shown := p
		if ansi.StringWidth(shown) > pathBudget {
			shown = ansi.Truncate(shown, pathBudget, "…")
		}
		var styled string
		if i == selIdx {
			styled = selMarker + selPathSt.Render(shown)
			if cur := ansi.StringWidth(styled); cur < width {
				styled += selPadSt.Render(strings.Repeat(" ", width-cur))
			} else if cur > width {
				styled = ansi.Cut(styled, 0, width)
			}
		} else {
			styled = "  " + paletteNameStyle.Render(shown)
			if cur := ansi.StringWidth(styled); cur < width {
				styled += strings.Repeat(" ", width-cur)
			} else if cur > width {
				styled = ansi.Cut(styled, 0, width)
			}
		}
		rows = append(rows, styled)
	}
	return strings.Join(rows, "\n")
}
