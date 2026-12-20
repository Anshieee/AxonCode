package tools

import (
	"strings"

	"golang.org/x/sys/windows"
)

// Expand 8.3 components without resolving junctions. A logical alias must
// keep its identity even if its destination changes.
func aliasKey(abs string) string {
	if strings.Contains(abs, "~") {
		if p, err := windows.UTF16PtrFromString(abs); err == nil {
			buf := make([]uint16, windows.MAX_PATH)
			for {
				n, err := windows.GetLongPathName(p, &buf[0], uint32(len(buf)))
				if err != nil || n == 0 {
					break
				}
				if int(n) < len(buf) {
					abs = windows.UTF16ToString(buf[:n])
					break
				}
				buf = make([]uint16, n+1)
			}
		}
	}
	return versionKey(abs)
}

// EvalSymlinks 在 Windows 上可能保留目录联接。用句柄查询最终路径，
// 同时支持普通符号链接和 junction，并允许其他读写和重命名操作。
func physicalExistingPath(path string) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if int(n) >= len(buf) {
			buf = make([]uint16, n+1)
			continue
		}
		name := windows.UTF16ToString(buf[:n])
		if rest, ok := strings.CutPrefix(name, `\\?\UNC\`); ok {
			return `\\` + rest, nil
		}
		return strings.TrimPrefix(name, `\\?\`), nil
	}
}
