package tui

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestWrapPlainLine(t *testing.T) {
	const red, reset = "\x1b[31m", "\x1b[0m"
	for _, tc := range []struct {
		name, input string
		width       int
		want        []string
	}{
		{"reset", red + "abcdef" + reset, 3, []string{"abc", "def"}},
		{"open", red + "abcdef", 3, []string{"abc", "def"}},
		{"color change", "a" + red + "bc\x1b[32mde" + reset + "f", 2, []string{"ab", "cd", "ef"}},
		{"one column", red + "a中文b" + reset, 1, []string{"a", "中", "文", "b"}},
		{"mixed", "中a文b", 3, []string{"中a", "文b"}},
		{"wide at edge", "ab中c", 3, []string{"ab", "中c"}},
		{"graphemes", "e\u0301👩‍💻x", 1, []string{"e\u0301", "👩‍💻", "x"}},
		{"spaces", " a  b ", 2, []string{" a", "  ", "b "}},
		{"empty", "", 1, []string{""}},
		{"only style", red + reset, 1, []string{""}},
		{"no width", "abc", 0, []string{"abc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plain := ansi.Strip(tc.input)
			// 先以预期行数为上限逐步验证进度，避免在有问题的余串上无限重试。
			rest := plain
			if tc.width > 0 {
				for range tc.want {
					if rest == "" {
						break
					}
					part, next := takePlainLine(rest, tc.width)
					if len(next) >= len(rest) || part+next != rest {
						t.Fatalf("invalid split of %q into %q and %q", rest, part, next)
					}
					rest = next
				}
				if rest != "" {
					t.Fatalf("unconsumed input %q", rest)
				}
			}
			got := wrapPlainLine(tc.input, tc.width)
			if !slices.Equal(got, tc.want) || strings.Join(got, "") != plain {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestToolsSegmentCrossLineColor(t *testing.T) {
	const raw = "~~~diff\n\x1b[31m+ abcdefghijklmnop\n\n- 中文中文中文\x1b[0m\n~~~\n\x1b[31m✗ Bash 失败: abcdefghijklmnop\x1b[0m"
	got := renderToolsSegment(raw, 14)
	if want := renderToolsSegment(ansi.Strip(raw), 14); got != want {
		t.Fatalf("tool styling or line breaks changed:\n%q\nwant %q", got, want)
	}
	if !strings.Contains(ansi.Strip(got), "\n  │ \n") {
		t.Fatalf("missing empty diff row: %q", got)
	}
}

func TestToolHeaderWrapPreservesArgument(t *testing.T) {
	for _, name := range []string{"Read", "LongTool"} {
		const width = 16
		arg := strings.Repeat("a", 21)
		if name == "LongTool" {
			arg = strings.Repeat("中", 6)
		}
		raw := name + " (\x1b[31m" + arg + "\x1b[0m)"
		lines := strings.Split(ansi.Strip(renderToolsSegment(raw, width)), "\n")
		for i, line := range lines {
			if ansi.StringWidth(line) > width {
				t.Fatalf("line %d overflow: %q", i, line)
			}
			if i > 0 {
				lines[i] = strings.TrimPrefix(line, "    ")
			}
		}
		if got, want := strings.Join(lines, ""), "● "+name+"("+arg+")"; got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
}

func TestWrapPlainLineLongColoredOutput(t *testing.T) {
	const n = 8192
	const unit = "ab中 "
	raw := strings.Repeat("\x1b[31m"+unit+"\x1b[0m", n)
	lines := wrapPlainLine(raw, 5)
	if len(lines) != n {
		t.Fatalf("got %d lines, want %d", len(lines), n)
	}
	for i, line := range lines {
		if line != unit {
			t.Fatalf("line %d: got %q, want %q", i, line, unit)
		}
	}
}
