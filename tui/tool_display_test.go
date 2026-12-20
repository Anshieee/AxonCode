package tui

import (
	"axoncode/tools"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func formatUpdatePreview(argsJSON string) string {
	return formatToolCallLine("Update", argsJSON)
}

// updatePreviewArgs 用 json.Marshal 构造 Update 工具的 args,
// 由标准库自动转义路径里的反斜杠,避免 Windows 上手写 JSON 因 \U/\s 非法转义导致 json.Unmarshal 失败。
func updatePreviewArgs(path, oldS, newS string) string {
	b, err := json.Marshal(map[string]string{
		"path":       path,
		"old_string": oldS,
		"new_string": newS,
	})
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestBatchUpdatePreviewMissingFile(t *testing.T) {
	// TUI 的其他测试可能已注入不同的工作区。仅在本用例的临时文件上建立行号缓存。
	defer tools.SetSandboxMode(tools.CurrentSandboxMode())
	tools.SetSandboxMode(tools.SandboxOff)
	path := filepath.Join(t.TempDir(), "sample")
	if err := os.WriteFile(path, []byte("first\nsecond"), 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"path": path, "edits": []any{map[string]any{"old_string": "second", "new_string": "changed"}}}
	if r := tools.EditFile(args); !r.Success {
		t.Fatal(r.Output)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	args["dry_run"] = true
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	if out := formatUpdatePreview(string(raw)); !strings.Contains(out, "2 - second") {
		t.Fatal(out)
	}
}

func TestBatchUpdateHistorySnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	raw, err := json.Marshal(map[string]any{"path": path, "dry_run": true, "edits": []any{map[string]string{"old_string": "target", "new_string": "changed"}}})
	if err != nil {
		t.Fatal(err)
	}
	var preview toolPreview
	for _, text := range []string{"a\ntarget", "a\nb\ntarget"} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if got := preview.callLine("Update", string(raw)); !strings.Contains(got, "2 - target") {
			t.Fatal(got)
		}
	}
	if got := formatToolCallLine("Update", string(raw)); !strings.Contains(got, "3 - target") {
		t.Fatal(got)
	}
}

func TestBatchUpdatePreviewLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sample")
	if err := os.WriteFile(path, []byte("top\r\none\r\ntwo\r\nthree"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		raw, err := json.Marshal(map[string]any{"path": path, "dry_run": dry, "edits": []any{
			map[string]string{"old_string": "three", "new_string": "3"},
			map[string]string{"old_string": "one\r\ntwo", "new_string": "1\n2"},
		}})
		if err != nil {
			t.Fatal(err)
		}
		out := formatUpdatePreview(string(raw))
		for _, want := range []string{"4 - three", "2 - one\n3 - two", "2 + 1\n3 + 2"} {
			if !strings.Contains(out, want) {
				t.Fatalf("dry_run=%v: missing %q in %s", dry, want, out)
			}
		}
	}
}

func TestBatchUpdatePreview(t *testing.T) {
	got := formatUpdatePreview(`{"path":"demo","dry_run":true,"edits":[{"old_string":"one","new_string":"1"},{"old_string":"two","new_string":""}]}`)
	for _, want := range []string{"Update (demo) (预览)", "edits[0]", "- one", "+ 1", "edits[1]", "- two"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in %s", want, got)
		}
	}
}

// 文件可读时 old/new 块都使用定位到的原文行号。
func TestUpdatePreviewLineNumbers(t *testing.T) {
	defer tools.SetSandboxMode(tools.CurrentSandboxMode())
	tools.SetSandboxMode(tools.SandboxOff)
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(path, []byte("line1\nline2\nline3\nline4\n"), 0o644); err != nil {
		t.Fatalf("write sample: %v", err)
	}
	args := updatePreviewArgs(path, "line2\nline3", "newA\nnewB")
	out := formatUpdatePreview(args)
	if !strings.Contains(out, "2 - line2") {
		t.Errorf("expected '2 - line2', got:\n%s", out)
	}
	if !strings.Contains(out, "3 - line3") {
		t.Errorf("expected '3 - line3', got:\n%s", out)
	}
	if !strings.Contains(out, "2 + newA") {
		t.Errorf("expected '2 + newA', got:\n%s", out)
	}
	if !strings.Contains(out, "3 + newB") {
		t.Errorf("expected '3 + newB', got:\n%s", out)
	}
}

// TestUpdatePreviewNoLineInfo 文件读不到 / 没匹配:退化成无行号渲染。
func TestUpdatePreviewNoLineInfo(t *testing.T) {
	args := updatePreviewArgs("/nonexistent/file.txt", "foo", "bar")
	out := formatUpdatePreview(args)
	if !strings.Contains(out, "- foo") {
		t.Errorf("expected '- foo' fallback, got:\n%s", out)
	}
	if !strings.Contains(out, "+ bar") {
		t.Errorf("expected '+ bar' fallback, got:\n%s", out)
	}
}

// TestColorizeDiffBlock fence 行不显示,+/- 行染色,sign 检测能跳过 leading 数字行号。
func TestColorizeDiffBlock(t *testing.T) {
	in := "📝 Update (x.go)\n\n~~~diff\n  42 - old\n  42 + new\n~~~"
	out := colorizeDiffBlock(in)
	if strings.Contains(out, "~~~") {
		t.Errorf("fence should be hidden, got:\n%s", out)
	}
	if !strings.Contains(out, "42 - old") {
		t.Errorf("content preserved, got:\n%s", out)
	}
	if !strings.Contains(out, "\x1b[") {
		t.Errorf("expected ANSI styling, got:\n%s", out)
	}
}

func TestUpdateTolerantLineInPreviewAndHistory(t *testing.T) {
	defer tools.SetSandboxMode(tools.CurrentSandboxMode())
	tools.SetSandboxMode(tools.SandboxOff)
	path := filepath.Join(t.TempDir(), "preview.txt")
	if err := os.WriteFile(path, []byte("prefix foo suffix\nfoo\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := updatePreviewArgs(path, "  foo", "BAR")
	if out := formatUpdatePreview(args); !strings.Contains(out, "\n2 - foo\n2 + BAR\n") {
		t.Fatal(out)
	}
	if r := tools.EditFile(map[string]any{"path": path, "old_string": "  foo", "new_string": "BAR"}); !r.Success {
		t.Fatal(r.Output)
	}
	var history toolPreview
	if out := history.callLine("Update", args); !strings.Contains(out, "\n2 + BAR\n") {
		t.Fatal(out)
	}
}

func TestUpdateLivePreviewResolvesCurrentTarget(t *testing.T) {
	defer tools.SetSandboxMode(tools.CurrentSandboxMode())
	tools.SetSandboxMode(tools.SandboxOff)
	path := filepath.Join(t.TempDir(), "preview.txt")
	write := func(content string) {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("target")
	if r := tools.EditFile(map[string]any{"path": path, "old_string": "target", "new_string": "new"}); !r.Success {
		t.Fatal(r.Output)
	}
	write("new\ntarget\ntarget")
	out := formatUpdatePreview(updatePreviewArgs(path, "target", "new"))
	if !strings.Contains(out, "候选第 2 行") || !strings.Contains(out, "候选第 3 行") || strings.Contains(out, "1 - target") {
		t.Fatal(out)
	}
	write("head\r\none\n\ttwo")
	out = formatUpdatePreview(updatePreviewArgs(path, "one\\n\\ttwo", "new"))
	if !strings.Contains(out, "2 - one\n3 - \ttwo") || !strings.Contains(out, "还原字面量转义") {
		t.Fatal(out)
	}
}
