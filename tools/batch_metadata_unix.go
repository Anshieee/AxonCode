//go:build linux || darwin

package tools

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// Linux POSIX ACL 通过扩展属性暴露。macOS 的独立 ACL 不在此检查范围内。
// 不向新内容移植来源文件的扩展属性（可能含 capabilities 或签名）。
func checkBatchMetadata(f *os.File, temp string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink > 1 {
		return fmt.Errorf("文件有多个硬链接，替换会断开链接")
	}
	replacement, err := os.Stat(temp)
	if err != nil {
		return err
	}
	dst := replacement.Sys().(*syscall.Stat_t)
	if st.Uid != dst.Uid || st.Gid != dst.Gid {
		return fmt.Errorf("无法保留原文件所有者或组")
	}
	// 同目录文件可能自动继承相同的 SELinux 标签。允许完全一致的
	// 属性，避免在启用标签的文件系统上拒绝所有批量编辑。
	fd := int(f.Fd())
	n, err := unix.Flistxattr(fd, nil)
	if errors.Is(err, unix.ENOTSUP) {
		return nil
	}
	if err != nil {
		return err
	}
	m, err := unix.Listxattr(temp, nil)
	if err != nil {
		return err
	}
	if n != m {
		return fmt.Errorf("无法保留原文件扩展属性")
	}
	if n == 0 {
		return nil
	}
	names := make([]byte, n)
	count, err := unix.Flistxattr(fd, names)
	if err != nil {
		return err
	}
	if count != n {
		return fmt.Errorf("文件扩展属性已变更")
	}
	for _, key := range bytes.Split(names[:n-1], []byte{0}) {
		name := string(key)
		size, err := unix.Fgetxattr(fd, name, nil)
		if err != nil {
			return err
		}
		// 不为资源分叉等超大属性分配无界缓冲区。
		if size > 1<<20 {
			return fmt.Errorf("扩展属性 %q 过大，无法验证", name)
		}
		a, b := make([]byte, size), make([]byte, size)
		na, err := unix.Fgetxattr(fd, name, a)
		if err != nil {
			return err
		}
		nb, err := unix.Getxattr(temp, name, b)
		if err != nil || na != size || nb != size || !bytes.Equal(a, b) {
			return fmt.Errorf("无法保留原文件扩展属性 %q", name)
		}
	}
	return nil
}
