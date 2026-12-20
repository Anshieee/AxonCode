package tools

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestFileVersionsShortAlias(t *testing.T) {
	path := batchFixture(t, "old")
	alias := filepath.Join(t.TempDir(), "long-directory-alias")
	batchDirectoryLink(t, filepath.Dir(path), alias)
	full := filepath.Join(alias, filepath.Base(path))
	p, err := windows.UTF16PtrFromString(full)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, len(full)+1)
	n, err := windows.GetShortPathName(p, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	if int(n) >= len(buf) {
		t.Fatal("short path exceeded buffer")
	}
	short := windows.UTF16ToString(buf[:n])
	if versionKey(short) == versionKey(full) {
		t.Skip("8.3 names disabled on test volume")
	}
	if aliasKey(short) != aliasKey(full) {
		t.Fatalf("%q and %q resolved to different aliases", short, full)
	}
}
