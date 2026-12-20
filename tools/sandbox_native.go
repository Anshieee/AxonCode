package tools

import (
	"os"
	"os/exec"
	"path/filepath"
)

// native OS 级隔离的跨平台共享部分。
//
// 思路:native 不再只靠黑名单字符串过滤,而是用各平台的 OS 机制做**文件写禁闭 + 进程隔离**:
//   - macOS: sandbox-exec(Seatbelt)——见 sandbox_native_darwin.go
//   - Linux: bubblewrap(bwrap)优先,无 bwrap 时退 Landlock(内核 ≥5.13)——见 sandbox_native_linux.go
//   - 其它(Windows 等):无 OS 隔离,退回软黑名单——见 sandbox_native_other.go
//
// 网络保持开(否则 go mod / npm / git fetch 全断)。可写目录由 nativeWritableRoots 统一提供。

// 平台探测只有在系统本身没有原生后端时才返回 (nil, nil)。
// Linux/macOS 探测或初始化失败必须中止，不能改用不受限的 shell。
type nativeLauncher func(command, cwd string, writable []string) (*exec.Cmd, error)

func nativeShellCmd(command, cwd string, ws *workspaceConfig) (*exec.Cmd, error) {
	launch, err := nativeBackend()
	if err != nil {
		return nil, err
	}
	if launch == nil {
		return plainShellCmd(command, cwd), nil
	}
	roots, err := nativeWritableRoots(ws)
	if err != nil {
		return nil, err
	}
	return launch(command, cwd, roots)
}

// cwd 只用于启动进程。授权来自配置的工作区和宿主的临时、缓存目录。
func nativeWritableRoots(ws *workspaceConfig) ([]string, error) {
	workspace, err := ws.nativeRoot()
	if err != nil {
		return nil, err
	}
	var cand []string

	// 临时目录(go/cc 等大量用)
	cand = append(cand, os.TempDir(), "/tmp", "/private/tmp", "/var/tmp")
	if t := os.Getenv("TMPDIR"); t != "" {
		cand = append(cand, t)
	}

	// 常见工具链缓存:写不进这些,go/npm/pip/cargo/maven/gradle 等会构建失败。
	if h, err := os.UserHomeDir(); err == nil {
		cand = append(cand,
			filepath.Join(h, ".cache"),            // XDG 通用 + pip
			filepath.Join(h, "Library", "Caches"), // macOS 通用(含 go-build 默认)
			filepath.Join(h, "go"),                // GOPATH 默认(pkg/mod)
			filepath.Join(h, ".cargo"), filepath.Join(h, ".rustup"),
			filepath.Join(h, ".npm"), filepath.Join(h, ".gradle"),
			filepath.Join(h, ".m2"), filepath.Join(h, ".gem"),
		)
	}
	// 显式环境变量覆盖默认位置(非默认 GOCACHE/GOPATH 等)
	for _, e := range []string{"GOCACHE", "GOPATH", "GOMODCACHE", "npm_config_cache", "PIP_CACHE_DIR", "XDG_CACHE_HOME"} {
		if v := os.Getenv(e); v != "" {
			cand = append(cand, v)
		}
	}

	// 可选目录须已存在，不为不存在或相对于当前目录的路径预授权。
	seen := map[string]bool{workspace: true}
	out := []string{workspace}
	for _, p := range cand {
		if !filepath.IsAbs(p) {
			continue
		}
		rp, err := filepath.EvalSymlinks(p)
		if err != nil || seen[rp] {
			continue
		}
		if info, err := os.Stat(rp); err != nil || !info.IsDir() {
			continue
		}
		seen[rp] = true
		out = append(out, rp)
	}
	return out, nil
}
