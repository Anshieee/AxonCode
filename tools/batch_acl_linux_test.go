package tools

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestBatchUpdateLinuxPOSIXACL(t *testing.T) {
	path := batchFixture(t, "old")
	// Linux posix_acl_xattr_header v2 + posix_acl_xattr_entry。
	// 添加一个具名用户以避免内核把 ACL 简化成普通权限位，无需安装 setfacl。
	const noID = 0xffffffff
	var acl bytes.Buffer
	if err := binary.Write(&acl, binary.LittleEndian, uint32(2)); err != nil {
		t.Fatal(err)
	}
	for _, entry := range []struct {
		Tag, Perm uint16
		ID        uint32
	}{
		{1, 6, noID},  // owner
		{2, 4, 65534}, // named user
		{4, 0, noID},  // group
		{16, 4, noID}, // mask
		{32, 0, noID}, // other
	} {
		if err := binary.Write(&acl, binary.LittleEndian, entry); err != nil {
			t.Fatal(err)
		}
	}
	const key = "system.posix_acl_access"
	if err := unix.Setxattr(path, key, acl.Bytes(), 0); err != nil {
		if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EPERM) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if r.Success || !strings.Contains(r.Output, "扩展属性") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "old")
	got := make([]byte, acl.Len())
	if n, err := unix.Getxattr(path, key, got); err != nil || n != acl.Len() || !bytes.Equal(got, acl.Bytes()) {
		t.Fatalf("ACL changed: %x %v", got, err)
	}
}
