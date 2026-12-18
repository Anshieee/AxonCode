//go:build linux || darwin

package tools

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBatchUpdateExtendedAttribute(t *testing.T) {
	path := batchFixture(t, "old")
	if err := unix.Setxattr(path, "user.axon_test", []byte("keep"), 0); err != nil {
		t.Skip(err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if r.Success || !strings.Contains(r.Output, "扩展属性") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "old")
}

func TestBatchUpdateExecutableMode(t *testing.T) {
	path := batchFixture(t, "old")
	if err := os.Chmod(path, 0750); err != nil {
		t.Fatal(err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if !r.Success {
		t.Fatal(r.Output)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0750 {
		t.Fatalf("unexpected mode: %v %v", info, err)
	}
}
