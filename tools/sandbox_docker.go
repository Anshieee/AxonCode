package tools

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Docker 沙箱后端:命令在常驻容器里跑(workspace 绑定挂载到 /workspace),真隔离。
// 容器按 workspace 和镜像命名复用，切换镜像不打断其他进程。
// 跨三平台靠 docker CLI(mac/win 用 Docker Desktop,linux 原生)。

const dockerMount = "/workspace" // 容器内挂载点

var (
	sbWorkspace atomic_string // 宿主 workspace 绝对路径(SetSandboxWorkspace 注入)
	sbImage     atomic_string // 容器镜像(默认 ubuntu:24.04,/sandbox docker <image> 可换)
	dockerMu    sync.Mutex    // 串行化容器生命周期操作
	// 只回收本次会话创建或启动的容器，避免影响同一工作区的其他进程。
	createdContainers = make(map[string]bool)
	startedContainers = make(map[string]bool)
)

// atomic_string 是个极简的并发安全字符串(避免引入 atomic.Value 的类型断言样板)。
type atomic_string struct {
	mu sync.RWMutex
	v  string
}

func (a *atomic_string) Store(s string) { a.mu.Lock(); a.v = s; a.mu.Unlock() }
func (a *atomic_string) Load() string   { a.mu.RLock(); defer a.mu.RUnlock(); return a.v }

// SetSandboxWorkspace 注入 workspace 绝对路径(docker 挂载 + cwd 换算用)。启动时调,同 SetCodeGraphRoot。
func SetSandboxWorkspace(dir string) {
	if abs, err := filepath.Abs(dir); err == nil {
		sbWorkspace.Store(abs)
	} else {
		sbWorkspace.Store(dir)
	}
}

// SandboxDockerImage 返回当前容器镜像(空则默认 ubuntu:24.04)。
func SandboxDockerImage() string {
	if v := sbImage.Load(); v != "" {
		return v
	}
	return "ubuntu:24.04"
}

// SetSandboxDockerImage 设置下次执行命令时使用的镜像。
func SetSandboxDockerImage(image string) { sbImage.Store(strings.TrimSpace(image)) }

// DockerAvailable 探测 docker 是否可用(已装且 daemon 在跑)。3s 超时,不挂死。
func DockerAvailable() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := exec.LookPath("docker"); err != nil {
		return fmt.Errorf("未找到 docker 命令(请安装 Docker)")
	}
	if out, err := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}").CombinedOutput(); err != nil {
		return fmt.Errorf("Docker daemon 未运行或不可达(请启动 Docker):%s", strings.TrimSpace(string(out)))
	}
	return nil
}

func sandboxKey(value string) string {
	h := sha1.Sum([]byte(value))
	return hex.EncodeToString(h[:])[:12]
}

// EnsureDockerContainer 保证容器在跑(没有则建、停了则启),返回容器 ID。串行化,避免并发重复建。
func EnsureDockerContainer() (string, error) {
	dockerMu.Lock()
	defer dockerMu.Unlock()

	ws := sbWorkspace.Load()
	if ws == "" {
		return "", fmt.Errorf("workspace 未设置,无法挂载")
	}
	image := SandboxDockerImage()
	workspace := sandboxKey(ws)
	name := "axoncode-sbx-" + workspace + "-" + sandboxKey(image)

	// 旧版只按工作区命名。保留旧容器，避免误删其他会话的资源。
	const format = `{{.Id}} {{.State.Running}} {{.Config.Image}} {{index .Config.Labels "axoncode-sandbox"}} {{index .Config.Labels "axoncode-workspace"}}`
	probe, done := context.WithTimeout(context.Background(), 5*time.Second)
	info, err := exec.CommandContext(probe, "docker", "inspect", "--type", "container", "-f", format, name).Output()
	done()
	if err == nil {
		fields := strings.Fields(string(info))
		if len(fields) != 5 || fields[3] != "1" || fields[4] != workspace {
			return "", fmt.Errorf("容器 %s 的 AxonCode 工作区标签不匹配，拒绝复用", name)
		}
		if fields[2] != image {
			return "", fmt.Errorf("容器 %s 实际镜像为 %s，配置为 %s。确认没有会话使用该容器后，运行 docker rename %s %s-old 再重试", name, fields[2], image, fields[0], name)
		}
		id := fields[0]
		if fields[1] == "true" {
			return id, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "docker", "start", id).CombinedOutput(); err != nil {
			return "", fmt.Errorf("启动已有容器失败:%s", strings.TrimSpace(string(out)))
		}
		if !createdContainers[id] {
			startedContainers[id] = true
		}
		return id, nil
	}

	// 新建:挂载 workspace、保活(sleep infinity)、网络默认开(bridge)。首次拉镜像可能较慢。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	args := []string{
		"run", "-d", "--name", name,
		"--label", "axoncode-sandbox=1",
		"--label", "axoncode-workspace=" + workspace,
		"-v", ws + ":" + dockerMount,
		"-w", dockerMount,
		image,
		"sleep", "infinity",
	}
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			out = exit.Stderr
		}
		return "", fmt.Errorf("创建容器失败(镜像 %s): %w %s", image, err, strings.TrimSpace(string(out)))
	}
	id := strings.TrimSpace(string(out))
	createdContainers[id] = true
	return id, nil
}

// StopSandboxContainer 删除本次创建的容器，已有容器只恢复为停止状态。
func StopSandboxContainer() {
	dockerMu.Lock()
	defer dockerMu.Unlock()
	// 每个容器独立计时，避免单次超时跳过后续清理。
	cleanup := func(args ...string) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "docker", args...).Run()
	}
	for id := range createdContainers {
		cleanup("rm", "-f", id)
	}
	for id := range startedContainers {
		cleanup("stop", id)
	}
	clear(createdContainers)
	clear(startedContainers)
}

// containerWorkdir 把宿主 cwd 换算成容器内路径(挂载点下)。cwd 为空或不在 workspace 内 → /workspace。
func containerWorkdir(cwd string) string {
	ws := sbWorkspace.Load()
	if cwd == "" || ws == "" {
		return dockerMount
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return dockerMount
	}
	rel, err := filepath.Rel(ws, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return dockerMount
	}
	return dockerMount + "/" + filepath.ToSlash(rel)
}

// ImagePresent 判断镜像是否本地已有(有则无需拉取)。
func ImagePresent(image string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "docker", "image", "inspect", image).Run() == nil
}

// PullImage 异步 `docker pull <image>`:拉完把结果发到 channel(nil=成功)再关闭;镜像已存在直接发 nil。
// 不解析进度——非 TTY 下 docker 不吐字节进度(进度条会一直 0%),UI 改用"拉取中…"动画,这里只关心成败。
func PullImage(ctx context.Context, image string) <-chan error {
	ch := make(chan error, 1)
	go func() {
		defer close(ch)
		if ImagePresent(image) {
			ch <- nil
			return
		}
		out, err := exec.CommandContext(ctx, "docker", "pull", image).CombinedOutput()
		if err != nil {
			if s := strings.TrimSpace(string(out)); s != "" {
				if i := strings.LastIndexByte(s, '\n'); i >= 0 {
					s = strings.TrimSpace(s[i+1:]) // 取最后一行,最贴近真正的报错
				}
				err = fmt.Errorf("%s", s)
			}
		}
		ch <- err
	}()
	return ch
}

// dockerExecCmd 构造"在容器里跑命令"的 exec.Cmd:确保容器在跑,再 docker exec。
func dockerExecCmd(command, cwd string) (*exec.Cmd, error) {
	id, err := EnsureDockerContainer()
	if err != nil {
		return nil, err
	}
	return exec.Command("docker", "exec", "-w", containerWorkdir(cwd), id, "sh", "-c", command), nil
}
