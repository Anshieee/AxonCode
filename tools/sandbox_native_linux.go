//go:build linux

package tools

import (
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// Linux native 隔离,按可用能力选择:
//   1. bubblewrap(bwrap):根只读 + 可写目录叠加 + PID/UTS/IPC namespace 隔进程。最强。
//   2. Landlock(内核 ≥5.13):纯文件写禁闭(无进程隔离),按路径授权、不改文件标签。无需装任何东西。
//   3. 均不可用时拒绝启动。
// 网络始终开(否则 go mod / npm / git fetch 全断)。可写目录由 nativeWritableRoots 统一提供。
//
// Landlock 的限制一旦施加于某进程便不可逆,所以不能加在长驻的 axoncode 上,只能加在"将要执行命令的那个
// 进程"里。做法是 re-exec 跳板:nativeShellCmd 让命令以「axoncode 自身 + 一组 env 标记」启动,启动后的
// axoncode 在 main() 最早处(RunSandboxTrampolineIfRequested)识别标记 → 施加 Landlock → exec 真正的
// sh -c <命令>。Landlock 限制随 execve 保留,从而约束到命令本身及其子进程。

const (
	sbxTrampolineEnv = "AXONCODE_SBX_LANDLOCK" // =1 标记本进程是 Landlock 跳板
	sbxWritableEnv   = "AXONCODE_SBX_WRITABLE" // NUL 分隔的路径字节经 base64 编码
	sbxShellEnv      = "AXONCODE_SBX_SHELL"
	sbxCmdEnv        = "AXONCODE_SBX_CMD" // 要执行的 shell 命令
)

var linuxShell = sync.OnceValues(func() (string, error) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		return "", fmt.Errorf("Linux 原生沙箱无法定位 sh: %w", err)
	}
	if !filepath.IsAbs(sh) {
		return "", fmt.Errorf("Linux 原生沙箱需要 sh 的绝对路径: %q", sh)
	}
	return sh, nil
})

var nativeBackend = sync.OnceValues(func() (nativeLauncher, error) {
	// 探测和执行使用同一可执行文件，不随命令的 cwd 或后续 PATH 变化。
	shell, err := linuxShell()
	if err != nil {
		return nil, err
	}
	bin, err := exec.LookPath("bwrap")
	if err == nil {
		err = probeBwrap(bin, shell)
		if err == nil {
			return func(command, cwd string, roots []string) (*exec.Cmd, error) {
				return exec.Command(bin, bwrapArgs(shell, command, cwd, roots)...), nil
			}, nil
		}
	}
	if landlockABIVersion() >= 1 {
		return landlockShellCmd, nil
	}
	return nil, fmt.Errorf("Linux 原生沙箱初始化失败，拒绝执行: bwrap: %v; Landlock 不可用", err)
})

// landlockABIVersion 用裸 syscall 查询内核 Landlock ABI 版本,返回 0 表示不支持
// (内核 <5.13 / 未编进 / 未在 cmdline 启用)。landlock_create_ruleset 在 attr=NULL、size=0、
// flags=LANDLOCK_CREATE_RULESET_VERSION 时直接返回 ABI 版本号(正整数)而非 fd。
// 走标准库 syscall(仅当前线程),不经 go-landlock/libpsx 的全线程同步,故 cgo/iscgo 下也安全。
func landlockABIVersion() int {
	r, _, e := syscall.Syscall(uintptr(unix.SYS_LANDLOCK_CREATE_RULESET), 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if e != 0 {
		return 0
	}
	return int(r)
}

func probeBwrap(bin, shell string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, bwrapArgs(shell, ":", "", nil)...).CombinedOutput()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func bwrapArgs(shell, command, cwd string, roots []string) []string {
	args := []string{
		"--ro-bind", "/", "/", // 整个根只读
		"--dev", "/dev", // 干净的 /dev
		"--proc", "/proc", // 配合 PID namespace 的新 /proc
		"--unshare-pid", "--unshare-uts", "--unshare-ipc", // 进程隔离
		"--die-with-parent", // axoncode 退出则沙箱进程一起死
	}
	// 候选根已过滤。若在启动前消失，绑定失败应中止启动。
	for _, p := range roots {
		args = append(args, "--bind", p, p)
	}
	if cwd != "" {
		args = append(args, "--chdir", cwd)
	}
	return append(args, shell, "-c", command)
}

// Unix 文件名允许冒号、换行和非 UTF-8 字节，只有 NUL 不可能出现在路径中。
func encodeWritableRoots(roots []string) string {
	return base64.StdEncoding.EncodeToString([]byte(strings.Join(roots, "\x00")))
}

func decodeWritableRoots(encoded string) ([]string, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("可写目录编码无效: %w", err)
	}
	roots := strings.Split(string(data), "\x00")
	for _, root := range roots {
		if !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return nil, fmt.Errorf("无效的可写目录 %q", root)
		}
	}
	return roots, nil
}

func landlockShellCmd(command, cwd string, roots []string) (*exec.Cmd, error) {
	shell, err := linuxShell()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("Landlock 跳板定位失败: %w", err)
	}
	c := exec.Command(exe)
	c.Dir = cwd
	c.Env = append(c.Environ(),
		sbxTrampolineEnv+"=1",
		sbxShellEnv+"="+shell,
		sbxWritableEnv+"="+encodeWritableRoots(roots),
		sbxCmdEnv+"="+command,
	)
	return c, nil
}

// RunSandboxTrampolineIfRequested 在 main 最早处运行。限制失败时绝不进入用户 shell。
func RunSandboxTrampolineIfRequested() {
	if os.Getenv(sbxTrampolineEnv) != "1" {
		return
	}
	shell := os.Getenv(sbxShellEnv)
	roots, err := decodeWritableRoots(os.Getenv(sbxWritableEnv))
	if err == nil && !filepath.IsAbs(shell) {
		err = fmt.Errorf("无效的 shell 路径 %q", shell)
	}
	if err == nil {
		// no_new_privs 与 Landlock 域是线程属性。限制和 exec 必须使用同一个
		// OS 线程，失败直接退出，绝不把受限线程交还给 Go 调度器。
		runtime.LockOSThread()
		err = applyLandlockRestrict(roots)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Landlock 沙箱初始化失败，拒绝执行:", err)
		os.Exit(126)
	}
	command := os.Getenv(sbxCmdEnv)
	os.Unsetenv(sbxTrampolineEnv)
	os.Unsetenv(sbxWritableEnv)
	os.Unsetenv(sbxCmdEnv)
	os.Unsetenv(sbxShellEnv)
	if err := syscall.Exec(shell, []string{"sh", "-c", command}, os.Environ()); err != nil {
		fmt.Fprintln(os.Stderr, "Landlock 沙箱启动 shell 失败:", err)
		os.Exit(127)
	}
}

// === Landlock 裸 syscall 施加 ===
//
// 不用 go-landlock 库:它在内核 ABI <V8 时必须把 PR_SET_NO_NEW_PRIVS 经 libpsx 同步到所有 OS 线程,
// 而 Go runtime 在 cgo/iscgo=true(axoncode 因 purego 动态链接正是如此)下拒绝该全线程 syscall 并 panic
// (issue #138)。这里改用标准库 syscall 在当前(已 LockOSThread 的)线程上直接施加 —— 因跳板施加完
// 立刻 execve、Landlock 域随 execve 继承,单线程足矣,且彻底不碰 libpsx。
//
// 参数结构体 / 常量取自 golang.org/x/sys/unix(内核 <linux/landlock.h> 的官方映射)。

// landlockFSReadExec 是只读根 / 授予的访问位:执行 + 读文件 + 列目录,不含任何写 / 改位。
const landlockFSReadExec = unix.LANDLOCK_ACCESS_FS_EXECUTE |
	unix.LANDLOCK_ACCESS_FS_READ_FILE |
	unix.LANDLOCK_ACCESS_FS_READ_DIR

// landlockHandledFS 返回该 ABI 下要"接管"(handle)的全部 FS 访问位。
// 只请求内核认识的位:V1 的 13 个基础位,Refer(≥V2)/Truncate(≥V3)/IoctlDev(≥V5)按版本叠加。
// 请求子集永不 EINVAL;授给可写根时用这整套(含写),授给只读根时只给其中的读 / 执行子集。
func landlockHandledFS(abi int) uint64 {
	var m uint64 = unix.LANDLOCK_ACCESS_FS_EXECUTE |
		unix.LANDLOCK_ACCESS_FS_WRITE_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE |
		unix.LANDLOCK_ACCESS_FS_READ_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_DIR |
		unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
		unix.LANDLOCK_ACCESS_FS_MAKE_CHAR |
		unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
		unix.LANDLOCK_ACCESS_FS_MAKE_REG |
		unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_FIFO |
		unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
		unix.LANDLOCK_ACCESS_FS_MAKE_SYM
	if abi >= 2 {
		m |= unix.LANDLOCK_ACCESS_FS_REFER
	}
	if abi >= 3 {
		m |= unix.LANDLOCK_ACCESS_FS_TRUNCATE
	}
	if abi >= 5 {
		m |= unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	return m
}

// applyLandlockRestrict 在当前 OS 线程施加 Landlock 文件写禁闭:读 / 执行整个根可,只写 writable 根。
// 必须在 runtime.LockOSThread() 之后、execve 之前调用。任何一步失败均中止启动。
func applyLandlockRestrict(writable []string) error {
	abi := landlockABIVersion()
	if abi < 1 {
		return fmt.Errorf("landlock 不可用")
	}
	handled := landlockHandledFS(abi)

	attr := unix.LandlockRulesetAttr{Access_fs: handled}
	fd, _, e := syscall.Syscall(uintptr(unix.SYS_LANDLOCK_CREATE_RULESET),
		uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if e != 0 {
		return fmt.Errorf("landlock_create_ruleset: %v", e)
	}
	defer syscall.Close(int(fd))

	// 读 / 执行整个根(不含写位),保证能跑二进制、读任意文件。
	if err := landlockAddPathRule(int(fd), "/", landlockFSReadExec); err != nil {
		return err
	}
	for _, dir := range writable {
		if err := landlockAddPathRule(int(fd), dir, handled); err != nil {
			return err
		}
	}

	// 非 root 下 landlock_restrict_self 要求先置 no_new_privs;单线程 prctl 即可(不经 libpsx)。
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("prctl(NO_NEW_PRIVS): %v", err)
	}
	if _, _, e := syscall.Syscall(uintptr(unix.SYS_LANDLOCK_RESTRICT_SELF), fd, 0, 0); e != 0 {
		return fmt.Errorf("landlock_restrict_self: %v", e)
	}
	return nil
}

// landlockAddPathRule 给 ruleset 加一条 path_beneath 规则:dir 子树允许 access 指定的访问位。
// 用 O_PATH 打开目录(轻量、不需读权限),fd 仅供本次 add_rule 引用。
func landlockAddPathRule(rulesetFd int, dir string, access uint64) error {
	dirFd, err := unix.Open(dir, unix.O_PATH|unix.O_CLOEXEC|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open %q: %v", dir, err)
	}
	defer unix.Close(dirFd)
	attr := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(dirFd)}
	if _, _, e := syscall.Syscall6(uintptr(unix.SYS_LANDLOCK_ADD_RULE),
		uintptr(rulesetFd), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&attr)), 0, 0, 0); e != 0 {
		return fmt.Errorf("landlock_add_rule %q: %v", dir, e)
	}
	return nil
}
