//go:build darwin

package tools

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// macOS native 隔离:用系统自带的 sandbox-exec(Seatbelt)。
// profile = 默认放行 → 禁止一切文件写 → 再放行 workspace + 临时 + 工具缓存。读和网络不限。
//
// 进程隔离:macOS 没有 PID namespace,给不出独立进程视图;能加的 deny signal/process-exec 一旦开
// 容易误杀正常子进程管理,得不偿失。所以 **mac 上只做文件写禁闭(实打实),进程隔离不强行做**。
// 要真正的进程隔离用 Linux(bwrap PID ns)或 docker。
//
// 注:sandbox-exec 被 Apple 标记 deprecated,但至今可用、也是系统级沙箱的同一套机制。

const seatbeltBin = "/usr/bin/sandbox-exec"

var nativeBackend = sync.OnceValues(func() (nativeLauncher, error) {
	if err := probeSeatbelt(seatbeltBin); err != nil {
		return nil, err
	}
	return seatbeltShellCmd, nil
})

func probeSeatbelt(bin string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// 使用实际策略模板探测，失败时将原因传给命令调用方。
	args := seatbeltArgs([]string{"/private/tmp"})
	out, err := exec.CommandContext(ctx, bin, append(args, "/usr/bin/true")...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("macOS Seatbelt 沙箱初始化失败，拒绝执行: %w %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func seatbeltShellCmd(command, cwd string, roots []string) (*exec.Cmd, error) {
	args := append(seatbeltArgs(roots), "/bin/sh", "-c", command)
	cmd := exec.Command(seatbeltBin, args...)
	cmd.Dir = cwd
	return cmd, nil
}

// 路径通过 sandbox-exec 的 -D 参数单独传递，不把路径内容拼入 SBPL。
func seatbeltArgs(writable []string) []string {
	var args []string
	var b strings.Builder
	b.WriteString("(version 1)\n(allow default)\n(deny file-write*)\n(allow file-write*\n")
	for i, path := range writable {
		key := fmt.Sprintf("AXON_ROOT_%d", i)
		args = append(args, "-D", key+"="+path)
		fmt.Fprintf(&b, "  (subpath (param %q))\n", key)
	}
	for _, lit := range []string{"/dev/null", "/dev/stdout", "/dev/stderr", "/dev/tty", "/dev/dtracehelper", "/dev/random", "/dev/urandom"} {
		fmt.Fprintf(&b, "  (literal %q)\n", lit)
	}
	b.WriteString("  (subpath \"/dev/fd\"))\n")
	return append(args, "-p", b.String())
}
