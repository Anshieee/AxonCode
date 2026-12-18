package tools

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// 同目录临时文件通常继承相同的 DACL。显式授权不同的文件不能直接替换。
// 这里不复制 NTFS 备用数据流、审计规则等附加元数据。
func checkBatchMetadata(f *os.File, temp string) error {
	handle := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.NumberOfLinks > 1 {
		return fmt.Errorf("文件有多个硬链接，替换会断开链接")
	}
	const fields = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	original, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, fields)
	if err != nil {
		return err
	}
	replacement, err := windows.GetNamedSecurityInfo(temp, windows.SE_FILE_OBJECT, fields)
	if err != nil {
		return err
	}
	if s := original.String(); s == "" || s != replacement.String() {
		return fmt.Errorf("无法保留原文件所有者、组或访问控制列表")
	}
	return nil
}
