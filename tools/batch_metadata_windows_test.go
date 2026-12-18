package tools

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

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
