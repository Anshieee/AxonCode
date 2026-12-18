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

// 路径被替换为 FIFO 时不等待写端，并拒绝跟随最后一段新出现的符号链接。
const batchOpenFlags = unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_NOCTTY

func checkBatchAttributes(os.FileInfo) error { return nil }

// Linux POSIX ACL 通过扩展属性暴露。macOS 的独立 ACL 另行检查。
// 不向新内容移植来源文件的扩展属性（可能含 capabilities 或签名）。
func checkBatchMetadata(f, temp *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st := info.Sys().(*syscall.Stat_t)
	if st.Nlink > 1 {
		return fmt.Errorf("文件有多个硬链接，替换会断开链接")
	}
	if err := checkBatchACL(f, temp); err != nil {
		return err
	}
	replacement, err := temp.Stat()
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
	tempFD := int(temp.Fd())
	m, err := unix.Flistxattr(tempFD, nil)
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
		nb, err := unix.Fgetxattr(tempFD, name, b)
		if err != nil || na != size || nb != size || !bytes.Equal(a, b) {
			return fmt.Errorf("无法保留原文件扩展属性 %q", name)
		}
	}
	return nil
}
