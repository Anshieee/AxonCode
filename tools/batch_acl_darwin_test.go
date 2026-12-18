package tools

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestBatchUpdateDarwinPlainACL(t *testing.T) {
	path := batchFixture(t, "old")
	src, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	temp, err := os.CreateTemp(t.TempDir(), "candidate")
	if err != nil {
		t.Fatal(err)
	}
	defer temp.Close()
	if err = temp.Chmod(0200); err != nil {
		t.Fatal(err)
	}
	if err = checkBatchACL(src, temp); err != nil {
		t.Fatalf("ordinary file and write-only candidate: %v", err)
	}
}

func TestBatchUpdateDarwinACL(t *testing.T) {
	path := batchFixture(t, "old")
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow read", path).CombinedOutput(); err != nil {
		t.Fatalf("set ACL: %s %v", out, err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if r.Success || !strings.Contains(r.Output, "含 macOS ACL") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "old")
}
