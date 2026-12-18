package tools

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const batchOpenFlags = 0

// 在创建临时文件之前拒绝 EFS，避免把解密后的内容写入普通文件。
func checkBatchAttributes(info os.FileInfo) error {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	if attrs&windows.FILE_ATTRIBUTE_ENCRYPTED != 0 {
		return fmt.Errorf("不支持批量替换 EFS 加密文件")
	}
	return nil
}

// FILE_STREAM_INFO 的第一项必须是唯一的默认数据流。缓冲区装不下
// 也应拒绝，避免漏掉长流名或大量备用数据流。
func checkBatchStreams(handle windows.Handle) error {
	// FILE_STREAM_INFO 含两个 LARGE_INTEGER，字节数组不能保证所需的对齐。
	var stream struct {
		next, nameBytes      uint32
		size, allocationSize int64
		name                 [512]uint16
	}
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&stream)), uint32(unsafe.Sizeof(stream))); err != nil {
		return fmt.Errorf("无法验证备用数据流: %w", err)
	}
	const defaultStream = "::$DATA"
	if stream.next != 0 || stream.nameBytes != uint32(2*len(defaultStream)) || windows.UTF16ToString(stream.name[:len(defaultStream)]) != defaultStream {
		return fmt.Errorf("文件含备用数据流，无法安全替换")
	}
	return nil
}

// 同目录临时文件通常继承相同的 DACL。显式授权不同的文件不能直接替换。
// 此处不读取需要额外权限的审计规则。
func checkBatchMetadata(f, temp *os.File) error {
	handle := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.NumberOfLinks > 1 {
		return fmt.Errorf("文件有多个硬链接，替换会断开链接")
	}
	dst, err := temp.Stat()
	if err != nil {
		return err
	}
	const ignored = windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NORMAL
	if (info.FileAttributes^dst.Sys().(*syscall.Win32FileAttributeData).FileAttributes)&^ignored != 0 {
		return fmt.Errorf("无法保留 Windows 文件属性")
	}
	// 按实际卷能力判断。网络卷若无法报告能力，仍执行完整检查；
	// 单个 API 返回 NOT_SUPPORTED 或 INVALID_PARAMETER 不能证明不存在数据流。
	var flags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &flags, nil, 0); err != nil {
		flags = windows.FILE_NAMED_STREAMS | windows.FILE_PERSISTENT_ACLS
	}
	return checkBatchVolume(handle, windows.Handle(temp.Fd()), flags)
}

func checkBatchVolume(handle, temp windows.Handle, flags uint32) error {
	if flags&windows.FILE_NAMED_STREAMS != 0 {
		if err := checkBatchStreams(handle); err != nil {
			return err
		}
	}
	if flags&windows.FILE_PERSISTENT_ACLS == 0 {
		return nil
	}
	const fields = windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION
	original, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, fields)
	if err != nil {
		return err
	}
	replacement, err := windows.GetSecurityInfo(temp, windows.SE_FILE_OBJECT, fields)
	if err != nil {
		return err
	}
	if s := original.String(); s == "" || s != replacement.String() {
		return fmt.Errorf("无法保留原文件所有者、组或访问控制列表")
	}
	return nil
}
