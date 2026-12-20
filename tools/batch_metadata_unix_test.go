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

func TestBatchUpdateFIFO(t *testing.T) {
	dir := t.TempDir()
	useWorkspace(t, dir)
	path := dir + "/fifo"
	if err := unix.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := testTarget(t, path).snapshot(-1); err == nil {
		t.Fatal("accepted FIFO snapshot")
	}
	// 模拟 Lstat 通过后路径被换成 FIFO。无需写端即可返回。
	if f, _, err := testTarget(t, path).openBatchFile(os.O_RDONLY); err == nil {
		f.Close()
		t.Fatal("accepted FIFO handle")
	}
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
