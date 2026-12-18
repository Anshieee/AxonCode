package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func batchFixture(t *testing.T, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "batch.txt")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
func checkBatchFile(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != want {
		t.Fatalf("got %q, %v; want %q", data, err, want)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files %v: %v", entries, err)
	}
}
func batchPair(old, new string) map[string]any {
	return map[string]any{"old_string": old, "new_string": new}
}

func TestBatchUpdateSnapshot(t *testing.T) {
	const original = "头\r\n中文🐈甲乙\r\n末尾"
	path := batchFixture(t, original)
	args := map[string]any{"path": path, "dry_run": true, "edits": []any{
		batchPair("乙", "丙"), batchPair("头\n", "开\n头\n"), batchPair("甲", "乙"), batchPair("末尾", ""),
	}}
	for _, preview := range []bool{true, false} {
		args["dry_run"] = preview
		r := Find("Update").Executor(args)
		if !r.Success {
			t.Fatal(r.Output)
		}
		for _, part := range []string{"edits[0] 原文第 2 行第 5 列", "edits[3] 原文第 3 行第 1 列", "-中文🐈甲乙", "+中文🐈乙丙", "-末尾", "@@ "} {
			if !strings.Contains(r.Output, part) {
				t.Fatalf("missing %q in %s", part, r.Output)
			}
		}
		if preview {
			checkBatchFile(t, path, original)
		} else {
			checkBatchFile(t, path, "开\r\n头\r\n中文🐈乙丙\r\n")
		}
	}
}

func TestBatchUpdateRejectsWholeBatch(t *testing.T) {
	const src = "abc aaa"
	path := batchFixture(t, src)
	for _, tc := range []struct {
		item   any
		reason string
	}{
		{batchPair("inserted", "x"), "未找到"},
		{batchPair("aa", "x"), "多处"},
		{batchPair("a", "x"), "多处"},
		{batchPair("bc", "x"), "重叠"},
		{batchPair("abc", "x"), "重叠"},
		{map[string]any{"old_string": "aaa"}, "new_string"},
		{map[string]any{"old_string": "aaa", "new_string": "", "path": "other"}, "仅允许"},
	} {
		r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("abc", "inserted"), tc.item}})
		if r.Success || !strings.Contains(r.Output, "edits[1]") || !strings.Contains(r.Output, tc.reason) {
			t.Errorf("%s: %s", tc.reason, r.Output)
		}
		checkBatchFile(t, path, src)
	}
}
func TestBatchUpdateReadOnly(t *testing.T) {
	path := batchFixture(t, "abc")
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(path, 0600)
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("a", "b"), batchPair("c", "d")}})
	if r.Success || !strings.Contains(r.Output, "写入失败") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "abc")
}
func TestBatchUpdateConcurrentChange(t *testing.T) {
	path := batchFixture(t, "old")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = commitBatch(path, info, []byte("old"), "bad"); err == nil {
		t.Fatal("accepted stale snapshot")
	}
	checkBatchFile(t, path, "new")
}

func TestBatchUpdateCompetingCommits(t *testing.T) {
	path := batchFixture(t, "old")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan string, 2)
	for _, next := range []string{"first", "second"} {
		go func() {
			if commitBatch(path, info, []byte("old"), next) != nil {
				results <- ""
				return
			}
			results <- next
		}()
	}
	a, b := <-results, <-results
	if (a == "") == (b == "") {
		t.Fatalf("expected one successful commit, got %q and %q", a, b)
	}
	checkBatchFile(t, path, a+b)
}
