package tools

import (
	"os"
	"strings"
	"testing"
)

func TestResolveEditTarget(t *testing.T) {
	content := "func f() {\n\tx := 1\n\treturn x\n}\n"

	cases := []struct {
		name      string
		search    string
		wantCount int
		wantText  string // 命中文件里的真实文本(唯一时)
	}{
		{"精确", "\tx := 1", 1, "\tx := 1"},
		{"行尾多空格", "\tx := 1   ", 1, "\tx := 1"},       // 模型尾部多敲了空格
		{"缩进漂移(空格代Tab)", "    x := 1", 1, "\tx := 1"}, // 模型用空格、文件是 Tab
		{"多行+缩进漂移", "    x := 1\n    return x", 1, "\tx := 1\n\treturn x"},
		{"不存在", "y := 2", 0, ""},
	}
	for _, c := range cases {
		match := resolveEditTarget(content, c.search, false)
		got, n := match.Actual, len(match.edits)
		if n != c.wantCount {
			t.Errorf("[%s] count=%d want %d", c.name, n, c.wantCount)
			continue
		}
		if c.wantCount == 1 && got != c.wantText {
			t.Errorf("[%s] actual=%q want %q", c.name, got, c.wantText)
		}
	}
}

func TestResolveEditTarget_Ambiguous(t *testing.T) {
	content := "a := 1\nb := 2\na := 1\n"
	// 精确出现 2 次 → count=2(上层据此要求 replace_all 或补上下文)
	if n := exactEditHits(content, "a := 1", false).count; n != 2 {
		t.Fatalf("精确多处应 count=2, got %d", n)
	}
	// 空白容差下也多处 → count>1,不返回真实文本
	m := resolveEditTarget(content, "a := 1  ", false)
	if m.Actual != "" || !strings.Contains(m.Message, "2 处") {
		t.Fatal(m)
	}
}

func TestUnescapeLiteralControls(t *testing.T) {
	if got := unescapeLiteralControls(`a\nb\tc`); got != "a\nb\tc" {
		t.Fatalf("got %q", got)
	}
}

func TestToLF(t *testing.T) {
	if lf, crlf := toLF("a\r\nb\r\n"); !crlf || lf != "a\nb\n" {
		t.Fatalf("toLF crlf=%v lf=%q", crlf, lf)
	}
	if _, crlf := toLF("a\nb\n"); crlf {
		t.Fatal("纯 LF 不应判 crlf")
	}
}

func TestLocateEditTargetLine(t *testing.T) {
	content := "package x\n\nfunc f() {\n\tx := 1\n\treturn x\n}\n"
	// 精确:第 4 行
	if got := LocateEditTargetLine(content, "\tx := 1"); got != 4 {
		t.Fatalf("精确 行号 got %d want 4", got)
	}
	// 缩进漂移(空格代 Tab):仍应定位到第 4 行
	if got := LocateEditTargetLine(content, "    x := 1"); got != 4 {
		t.Fatalf("容差 行号 got %d want 4", got)
	}
	// CRLF 文件 + LF needle:仍应定位
	crlf := strings.ReplaceAll(content, "\n", "\r\n")
	if got := LocateEditTargetLine(crlf, "\tx := 1"); got != 4 {
		t.Fatalf("CRLF 行号 got %d want 4", got)
	}
	// 找不到 → 0
	if got := LocateEditTargetLine(content, "nope"); got != 0 {
		t.Fatalf("找不到应 0, got %d", got)
	}
}

func TestEditFile_RecordsLine(t *testing.T) {
	dir := t.TempDir()
	// workspace 未注入时 confineToWorkspace 放行,临时绝对路径直接可写。
	p := dir + "/f.txt"
	if err := os.WriteFile(p, []byte("l1\nl2\ntarget\nl4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := EditFile(map[string]any{"path": p, "old_string": "target", "new_string": "TARGET"})
	if !res.Success {
		t.Fatalf("edit 失败: %s", res.Output)
	}
	// 编辑后再取:行号应是命中段的真实起始行(第 3 行),与"改后文件已无 target"无关
	if ln, ok := RecordedEditLine(p, "target"); !ok || ln != 3 {
		t.Fatalf("RecordedEditLine got (%d,%v) want (3,true)", ln, ok)
	}
}

func TestUpdateFailureRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, source, old, reason string
		all                       bool
	}{
		{"missing", "abc\n", "unknown", "无候选行", false},
		{"stale", "one\nfunc a\n  changed\nend\n", "func a\n  old\nend", "上下文可能已过期", false},
		{"newline", "top\r\nlast", "last\n", "换行差异", false},
		{"cr", "top\na\rb", "a\nb", "换行差异", false},
		{"overlap", "aaa", "aa", "多处", false},
		{"repeated-lines", "prefix foo suffix\r\nfoo\r\nfoo\r\n", "  foo", "2 处", false},
		{"repeated-lines-all", "prefix foo suffix\nfoo\nfoo", "  foo", "2 处", true},
		{"escaped", "one\nx\ny\nx\ny", "x\\ny", "多处", false},
		{"similar", "if a:\n    run()\nif b:\n\trun()\n", "  run()  ", "多处", false},
		{"tolerant-all", "if a:\n    run()\nif b:\n\trun()\n", "  run()  ", "多处", true},
		{"indent", "if a:\n    run()\nstop()\n", "if a:\n    run()\n    stop()", "缩进", false},
		{"blank", "text\n\nend", "  ", "无候选行", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := batchFixture(t, tc.source)
			preview, ok := PreviewEditFile(path, tc.old, tc.all)
			r := EditFile(map[string]any{"path": path, "old_string": tc.old, "new_string": "X", "replace_all": tc.all})
			if !ok || preview.Line != 0 || r.Success || r.Output != "错误: "+preview.Message || !strings.Contains(r.Output, tc.reason) || !strings.Contains(r.Output, "Read(offset=") {
				t.Fatal(preview, r)
			}
			if _, found := RecordedEditLine(path, tc.old); found {
				t.Fatal("failed edit cached")
			}
			checkBatchFile(t, path, tc.source)
		})
	}
}

func TestUpdateResolvedRanges(t *testing.T) {
	for _, tc := range []struct {
		source, old, newText, want string
		all                        bool
		line                       int
	}{
		// #28: 容差命中的整行也可能是前文的子串，写入和行号必须沿用整行区间。
		{"prefix foo suffix\nfoo\n", "  foo", "BAR", "prefix foo suffix\nBAR\n", false, 2},
		{"前文 foo suffix\r\nfoo\r\n", "  foo\r\n", "BAR\r\n", "前文 foo suffix\r\nBAR\r\n", false, 2},
		{"prefix foo suffix\r\nfoo", "  foo", "BAR", "prefix foo suffix\r\nBAR", false, 2},
		{"prefix foo suffix\nfoo\n", "foo", "BAR", "prefix BAR suffix\nBAR\n", true, 1},
		{"prefix  foo suffix\nfoo\n", "  foo", "BAR", "prefixBAR suffix\nfoo\n", false, 1},
		{"prefix target suffix\ntarget\n", "target   ", "done", "prefix target suffix\ndone\n", false, 2},
		{"a\r\nb\nc\r\nd\n", "b\nc", "B\nC", "a\r\nB\r\nC\r\nd\n", false, 2},
		{"a\n\tb\nc\n", "    b\n", "B\n", "a\nB\nc\n", false, 2},
		{"a\r\nb\r\n\tc\n", "b\\r\\n\\tc", "done", "a\r\ndone\n", false, 2},
		{"a\\nb\na\nb", "a\\nb", "x", "x\na\nb", false, 1},
		{"aaaaa", "aa", "x", "xxa", true, 1},
		{"x\r\ny\nx\r\ny", "x\\ny", "z", "z\nz", true, 1},
	} {
		path := batchFixture(t, tc.source)
		preview, ok := PreviewEditFile(path, tc.old, tc.all)
		r := EditFile(map[string]any{"path": path, "old_string": tc.old, "new_string": tc.newText, "replace_all": tc.all})
		if !ok || preview.Line != tc.line || !r.Success || !strings.Contains(r.Output, preview.Message) {
			t.Fatal(tc, preview, r)
		}
		checkBatchFile(t, path, tc.want)
		if line, ok := RecordedEditLine(path, tc.old); !ok || line != tc.line {
			t.Fatalf("old_string=%q: RecordedEditLine = (%d, %v), want (%d, true)", tc.old, line, ok, tc.line)
		}
	}
}

func TestUpdateBoundedDiagnostics(t *testing.T) {
	source := strings.Repeat("start"+strings.Repeat("界", 1000)+"hidden\n", 30)
	path := batchFixture(t, source)
	for _, args := range []map[string]any{
		{"path": path, "old_string": "start", "new_string": "done"},
		{"path": path, "edits": []any{batchPair("start", "done")}, "dry_run": true},
	} {
		r := EditFile(args)
		if r.Success || strings.Count(r.Output, "候选第") != 3 || !strings.Contains(r.Output, "候选第 3 行") || strings.Contains(r.Output, "hidden") || len(r.Output) > 1024 || strings.Contains(r.Output, "�") {
			t.Fatal(r.Output)
		}
		checkBatchFile(t, path, source)
	}
}
