package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
)

// native 在 macOS 使用 Seatbelt，Linux 优先使用 bubblewrap，其次使用 Landlock。
// 这两个平台无法建立隔离时拒绝启动。Windows 等没有原生后端的平台保留软策略。
// docker 在容器中执行命令。off 显式关闭隔离。
//
// 启用隔离时,axoncode 自己的写文件工具(Write/Edit)经 confineToWorkspace 强制只写 workspace 内
// (落盘由 Go 亲手做,任何平台都生效)。
//
// 切换:TUI 的 /sandbox 命令;Bash 执行前在 RunCommand 里过 SandboxCheck,执行时由 sandboxCmd 套隔离。

type SandboxMode string

const (
	SandboxOff    SandboxMode = "off"    // 完全关闭:命令不套隔离/不查黑名单,Write/Edit 也不限 workspace
	SandboxNative SandboxMode = "native" // 默认:原生隔离，仅未实现原生后端的平台使用软策略
	SandboxDocker SandboxMode = "docker" // 容器隔离
)

// sandboxMode 当前模式(进程内,默认 native)。原子存取,TUI 改 / 执行读。
var sandboxMode atomic.Value // SandboxMode

func init() { sandboxMode.Store(SandboxNative) }

// SetSandboxMode 设置当前沙箱模式。
func SetSandboxMode(m SandboxMode) {
	semantic.Lock()
	defer semantic.Unlock()
	if CurrentSandboxMode() != m {
		closeServersLocked()
		sandboxMode.Store(m)
	}
}

// CurrentSandboxMode 返回当前沙箱模式(默认 native)。
func CurrentSandboxMode() SandboxMode {
	if v, ok := sandboxMode.Load().(SandboxMode); ok && v != "" {
		return v
	}
	return SandboxNative
}

// dangerousRule 是 native 黑名单的一条:命中 re 即拒,reason 给用户看。
type dangerousRule struct {
	re     *regexp.Regexp
	reason string
}

// dangerousRules 是 native 软策略的黑名单(放行其余,不影响正常 build/test/git/grep)。
// (?i) 大小写不敏感以兼容各 shell / Windows;best-effort,可被混淆绕过(那是 docker 的活)。
// 覆盖 unix + windows 的明显作死命令。
var dangerousRules = []dangerousRule{
	{regexp.MustCompile(`(?i)(^|[\s;&|(])sudo(\s|$)`), "提权(sudo)"},
	{regexp.MustCompile(`(?i)(^|[\s;&|(])su(\s|$)`), "切换用户(su)"},
	{regexp.MustCompile(`(?i)\brm\s+-[a-z]*[rf][a-z]*\s+(/|~|\$HOME)(\s|/|\*|$)`), "删除根/家目录(rm -rf /|~)"},
	{regexp.MustCompile(`(?i)\bmkfs\b`), "格式化文件系统(mkfs)"},
	{regexp.MustCompile(`(?i)\bdd\b[^\n]*\bof=/dev/`), "写裸设备(dd of=/dev/…)"},
	{regexp.MustCompile(`(?i)>\s*/dev/(sd|nvme|hd|disk)`), "重定向到磁盘设备"},
	{regexp.MustCompile(`(?i)(^|[\s;&|])(shutdown|reboot|halt|poweroff)(\s|$)`), "关机/重启"},
	{regexp.MustCompile(`(?i)(curl|wget)\b[^\n|]*\|\s*(sudo\s+)?(ba|z|da|c|k)?sh(\s|$)`), "远程管道进 shell(供应链风险:curl … | sh)"},
	{regexp.MustCompile(`:\s*\(\s*\)\s*\{[^}]*:\s*\|\s*:`), "fork 炸弹"},
	{regexp.MustCompile(`(?i)\bchmod\s+-[a-z]*r[a-z]*\s+777\s+/(\s|$)`), "递归 777 根目录"},
	// Windows
	{regexp.MustCompile(`(?i)\bformat\s+[a-z]:`), "格式化磁盘(format)"},
	{regexp.MustCompile(`(?i)\b(del|erase)\b[^\n]*\s/[sq][^\n]*\s+[a-z]:\\`), "递归强删盘根(del /s /q)"},
	{regexp.MustCompile(`(?i)\b(rd|rmdir)\b[^\n]*\s/s[^\n]*\s+[a-z]:\\`), "递归删目录(rd /s)"},
}

// SandboxCheck 在执行命令前按当前沙箱模式做预检。返回非 nil 即拒绝执行。
func SandboxCheck(command string) error {
	switch CurrentSandboxMode() {
	case SandboxOff, SandboxDocker:
		return nil // off:不设防;docker:容器即边界
	default: // native
		launch, err := nativeBackend()
		if err != nil {
			return err
		}
		if launch != nil {
			return nil // OS 级隔离即边界,不再套黑名单
		}
		return nativePolicyCheck(command) // 无 OS 隔离的平台,退回软黑名单兜底
	}
}

// NativeIsolationActive 报告 native 模式下是否启用了 OS 级隔离(供 UI 显示保护级别)。
func NativeIsolationActive() bool {
	launch, err := nativeBackend()
	return err == nil && launch != nil
}

// NativeIsolationError distinguishes failed initialization from soft-policy platforms.
func NativeIsolationError() error {
	_, err := nativeBackend()
	return err
}

// sandboxCmd 按当前沙箱模式构造可执行的 *exec.Cmd:
// off→裸 shell(不隔离);native→OS 隔离(初始化失败则拒绝启动);docker→容器内 exec。
// 前台(command.go)与后台(bg.go)都用它。
func sandboxCmd(command, cwd string) (*exec.Cmd, error) {
	switch CurrentSandboxMode() {
	case SandboxDocker:
		return dockerExecCmd(command, cwd)
	case SandboxOff:
		return plainShellCmd(command, cwd), nil
	default: // native
		return nativeShellCmd(command, cwd, sbWorkspace.Load())
	}
}

// plainShellCmd 不套任何隔离,只按平台选 shell。off 模式 + 各平台 native 的"无 OS 隔离"退化路径共用。
// 按平台分文件实现(shell_windows.go / shell_other.go):Windows 需绕过 Go 的参数转义(见 issue #171),
// 用到只在 windows 构建下存在的 syscall.SysProcAttr.CmdLine,故不能写在本跨平台文件里。

// Write 可以新建多级目录。只拼回不存在的路径分量；遇到悬空链接时
// 必须拒绝，否则 Write 可能跟随该链接在工作区外创建文件。
// 此处不固定父目录句柄，无法防止外部进程在解析与写入之间替换目录。
func physicalWritePath(abs string) (string, error) {
	parent := abs
	for {
		_, err := os.Lstat(parent)
		if err == nil {
			break
		}
		if !os.IsNotExist(err) || filepath.Dir(parent) == parent {
			return "", err
		}
		parent = filepath.Dir(parent)
	}
	real, err := physicalExistingPath(parent)
	if err != nil {
		return "", err
	}
	suffix, err := filepath.Rel(parent, abs)
	if err != nil {
		return "", err
	}
	return filepath.Join(real, suffix), nil
}

// confineToWorkspace 用物理路径检查归属，并将同一路径交给文件锁和实际读写。
// 这是 axoncode 写文件工具(Write/Edit)能"真正强制"的边界:落盘由 axoncode 自己在 Go 里做,
// 不像 Bash 命令只能看字符串。两种沙箱模式下都生效(文件工具始终写宿主,理应锁在 workspace)。
// workspace 未注入时(启动时必注入,极少触发)退化为放行,不阻断正常使用。
func confineToWorkspace(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("路径错误: %v", err)
	}
	target, err := physicalWritePath(abs)
	if err != nil {
		return "", err
	}
	ws := sandboxWorkspace()
	if CurrentSandboxMode() == SandboxOff || ws == "" {
		return target, nil
	}
	root, err := physicalExistingPath(ws)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("拒绝写入 workspace 外的文件:%s(沙箱只允许修改 workspace 内的文件)", abs)
	}
	return target, nil
}

// nativePolicyCheck 跑 native 黑名单。命中返回原因;否则放行。
func nativePolicyCheck(command string) error {
	for _, r := range dangerousRules {
		if r.re.MatchString(command) {
			return fmt.Errorf("native 沙箱拒绝执行 —— %s。如确需运行不可信命令,请切到 docker 沙箱(/sandbox docker)", r.reason)
		}
	}
	return nil
}
