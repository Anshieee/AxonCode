package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBatchUpdateWindowsVolumeCapabilities(t *testing.T) {
	// 无持久 ACL 和命名流的卷不应调用这两个 API。其他卷的查询失败必须阻止提交。
	for _, flags := range []uint32{0, windows.FILE_NAMED_STREAMS, windows.FILE_PERSISTENT_ACLS, windows.FILE_NAMED_STREAMS | windows.FILE_PERSISTENT_ACLS} {
		err := checkBatchVolume(0, 0, flags)
		if (err == nil) != (flags == 0) {
			t.Fatalf("flags=%x: %v", flags, err)
		}
	}
}

func TestBatchUpdateWindowsADS(t *testing.T) {
	path := batchFixture(t, "old")
	stream := path + ":axon-test"
	if err := os.WriteFile(stream, []byte("extra"), 0600); err != nil {
		t.Skip(err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if r.Success || !strings.Contains(r.Output, "备用数据流") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "old")
	if data, err := os.ReadFile(stream); err != nil || string(data) != "extra" {
		t.Fatalf("lost stream: %q %v", data, err)
	}
}

func TestBatchUpdateWindowsHidden(t *testing.T) {
	path := batchFixture(t, "old")
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_HIDDEN); err != nil {
		t.Fatal(err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if r.Success || !strings.Contains(r.Output, "文件属性") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "old")
	if attrs, err := windows.GetFileAttributes(p); err != nil || attrs&windows.FILE_ATTRIBUTE_HIDDEN == 0 {
		t.Fatalf("lost hidden attribute: %v", err)
	}
}

func TestBatchUpdateWindowsTempPermission(t *testing.T) {
	path := batchFixture(t, "old")
	dir := filepath.Dir(path)
	// 仅禁止在本测试的目录内创建文件，已有文件仍可写。其他权限继续继承。
	sd, err := windows.SecurityDescriptorFromString("D:(D;;0x2;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	r := EditFile(map[string]any{"path": path, "edits": []any{batchPair("old", "new")}})
	if r.Success || !strings.Contains(r.Output, "本批次未提交") || !strings.Contains(r.Output, ".axon-update-") {
		t.Fatal(r.Output)
	}
	checkBatchFile(t, path, "old")
}
