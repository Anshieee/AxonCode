//go:build linux

package tools

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// TestMain 复刻 axoncode main() 的最早一步:带跳板标记的子进程走 Landlock 跳板,施加后 exec 真命令、永不返回。
// 没有这一步,下面端到端测试 re-exec 出来的子测试进程就不会进跳板(issue #138 的修复点正是这条路径)。
func TestMain(m *testing.M) {
	RunSandboxTrampolineIfRequested()
	os.Exit(m.Run())
}

// landlockHandledFS 的掩码必须与内核 ABI 逐级对齐(对照 go-landlock 的 abiInfos:
// V1=(1<<13)-1、V2=(1<<14)-1、V3=(1<<15)-1、V5=(1<<16)-1)。写错一位 = 要么 EINVAL 要么沙箱漏写。
func TestLandlockHandledFSMask(t *testing.T) {
	cases := []struct {
		abi  int
		want uint64
	}{
		{1, 0x1fff}, // 13 个基础位
		{2, 0x3fff}, // + REFER
		{3, 0x7fff}, // + TRUNCATE
		{4, 0x7fff}, // V4 只加了 net,FS 位不变
		{5, 0xffff}, // + IOCTL_DEV
		{8, 0xffff}, // 更高版本 FS 位不再增加
	}
	for _, c := range cases {
		if got := landlockHandledFS(c.abi); got != c.want {
			t.Errorf("landlockHandledFS(%d) = %#x, want %#x", c.abi, got, c.want)
		}
	}
	// 只读根的访问位必须是"读/执行",且不含任何写 / 改 / refer / truncate 位。
	writeBits := landlockHandledFS(8) &^ (unix.LANDLOCK_ACCESS_FS_EXECUTE |
		unix.LANDLOCK_ACCESS_FS_READ_FILE | unix.LANDLOCK_ACCESS_FS_READ_DIR)
	if landlockFSReadExec&writeBits != 0 {
		t.Errorf("只读根访问位 %#x 不应含任何写位", landlockFSReadExec)
	}
}

func TestLandlockTrampolineConfinesWrites(t *testing.T) {
	if landlockABIVersion() < 1 {
		t.Skip("Landlock unavailable")
	}
	testNativeWriteBoundary(t, landlockShellCmd)
}

func TestLandlockWritableRoots(t *testing.T) {
	roots := []string{"/workspace:a:b", "/tmp/引号\"=\\\n", "/tmp/\xff"}
	got, err := decodeWritableRoots(encodeWritableRoots(roots))
	if err != nil || !slices.Equal(got, roots) {
		t.Fatalf("decoded %q: %v", got, err)
	}
	for _, encoded := range []string{"", "not-base64", encodeWritableRoots([]string{"relative"}), encodeWritableRoots([]string{"/tmp", ""})} {
		if _, err := decodeWritableRoots(encoded); err == nil {
			t.Fatalf("accepted %q", encoded)
		}
	}
}

func TestLandlockInitializationStopsBeforeShell(t *testing.T) {
	dir := t.TempDir()
	for _, roots := range [][]string{nil, {dir, filepath.Join(dir, "missing")}} {
		cmd, err := landlockShellCmd("echo ran > marker", dir, roots)
		if err != nil {
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState.ExitCode() != 126 || !strings.Contains(string(out), "Landlock 沙箱初始化失败") {
			t.Fatalf("roots %q: %v: %s", roots, err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
			t.Fatalf("shell ran: %v", err)
		}
	}
}

func TestLandlockTrampolineReportsFirstInvalidInput(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ encoded, want string }{
		{"not-base64", "可写目录编码无效"},
		{encodeWritableRoots([]string{dir}), "无效的 shell 路径"},
	} {
		cmd, err := landlockShellCmd("echo ran > marker", dir, []string{dir})
		if err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, sbxWritableEnv+"="+tc.encoded, sbxShellEnv+"=relative")
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 126 || !strings.Contains(string(out), tc.want) {
			t.Fatalf("want exit 126 and %q, got %v: %s", tc.want, err, out)
		}
		if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
			t.Fatalf("unexpected marker: %v", err)
		}
	}
}

func TestBwrapPolicy(t *testing.T) {
	roots := []string{"/work:a", "/tmp/a\nb"}
	args := bwrapArgs("/custom/bin/sh", "echo ok", "/elsewhere", roots)
	i := slices.Index(args, "--bind")
	want := []string{"--bind", roots[0], roots[0], "--bind", roots[1], roots[1], "--chdir", "/elsewhere", "/custom/bin/sh", "-c", "echo ok"}
	if i < 0 || !slices.Equal(args[i:], want) {
		t.Fatalf("unexpected arguments %q", args)
	}
}

func TestBwrapWriteBoundary(t *testing.T) {
	bin, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip(err)
	}
	shell, err := linuxShell()
	if err != nil {
		t.Fatal(err)
	}
	if err := probeBwrap(bin, shell); err != nil {
		t.Skipf("bwrap unavailable: %v", err)
	}
	testNativeWriteBoundary(t, func(command, cwd string, roots []string) (*exec.Cmd, error) {
		return exec.Command(bin, bwrapArgs(shell, command, cwd, roots)...), nil
	})
}

func TestBwrapProbeDiagnostic(t *testing.T) {
	shell, err := linuxShell()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "bwrap")
	if err := os.WriteFile(bin, []byte("#!"+shell+"\necho namespace-unavailable >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := probeBwrap(bin, shell); err == nil || !strings.Contains(err.Error(), "namespace-unavailable") {
		t.Fatal(err)
	}
}
