package tools

import (
	"fmt"
	"os"
	"runtime"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
)

// 使用系统 libc 的 acl_get_fd，支持无 cgo 的发行构建。
var darwinACL = sync.OnceValues(func() (func(int) error, error) {
	var get func(int32) uintptr
	var free func(uintptr) int32
	var errno func() *int32
	for name, fn := range map[string]any{"acl_get_fd": &get, "acl_free": &free, "__error": &errno} {
		sym, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return nil, err
		}
		purego.RegisterFunc(fn, sym)
	}
	return func(fd int) error {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		code := errno()
		*code = 0
		acl := get(int32(fd))
		if acl != 0 {
			free(acl)
			return fmt.Errorf("文件含 macOS ACL，无法安全替换")
		}
		// filesec_get_property(FILESEC_ACL) 在未设置 ACL 时返回 ENOENT。
		if e := syscall.Errno(*code); e != syscall.ENOENT {
			return fmt.Errorf("无法验证 macOS ACL: %v", e)
		}
		return nil
	}, nil
})

func checkBatchACL(f *os.File, temp string) error {
	check, err := darwinACL()
	if err != nil {
		return err
	}
	if err = check(int(f.Fd())); err != nil {
		return err
	}
	dst, _, err := openBatchFile(temp, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer dst.Close()
	return check(int(dst.Fd()))
}
