package tools

import (
	"os/exec"
	"strings"
	"testing"
)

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
