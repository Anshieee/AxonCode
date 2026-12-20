package tools

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Keep the configured directory identity even if a workspace alias is redirected.
type workspaceConfig struct {
	path string
	info os.FileInfo
	err  error
}

var sbWorkspace atomic.Pointer[workspaceConfig]

func sandboxWorkspace() string {
	if ws := sbWorkspace.Load(); ws != nil {
		return ws.path
	}
	return ""
}

// SetSandboxWorkspace configures both the command sandbox and host file tools.
func SetSandboxWorkspace(dir string) {
	if strings.TrimSpace(dir) == "" {
		sbWorkspace.Store(nil)
		return
	}
	ws := &workspaceConfig{}
	ws.path, ws.err = filepath.Abs(dir)
	if ws.err == nil {
		// Stat through a handle so Windows captures the file ID immediately.
		var root *os.Root
		root, ws.err = os.OpenRoot(ws.path)
		if ws.err == nil {
			ws.info, ws.err = root.Stat(".")
			root.Close()
		}
	}
	sbWorkspace.Store(ws)
}

// abs is for version keys, locking and display only. All I/O uses name
// relative to the same open root, including temporary files and cleanup.
type fileTarget struct {
	abs, name string
	root      *os.Root
	ws        *workspaceConfig
}

func (t fileTarget) close() {
	if t.root != nil {
		t.root.Close()
	}
}

func (t fileTarget) lstat(name string) (os.FileInfo, error) {
	if t.root == nil {
		return os.Lstat(name)
	}
	return t.root.Lstat(name)
}

func (t fileTarget) open(flags int, perm os.FileMode) (*os.File, error) {
	if t.root == nil {
		return os.OpenFile(t.name, flags, perm)
	}
	return t.root.OpenFile(t.name, flags, perm)
}

func (t fileTarget) mkdirParents() error {
	dir := filepath.Dir(t.name)
	if t.root == nil {
		return os.MkdirAll(dir, 0755)
	}
	return t.root.MkdirAll(dir, 0755)
}

func (t fileTarget) temp() (*os.File, string, error) {
	dir := filepath.Dir(t.name)
	leaf := ".axon-update-" + rand.Text()
	name := filepath.Join(dir, leaf)
	if t.root == nil {
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		return f, name, err
	}
	f, err := createRootTemp(t.root, dir, leaf)
	return f, name, err
}

func (t fileTarget) remove(name string) {
	if t.root == nil {
		os.Remove(name)
		return
	}
	t.root.Remove(name)
}

func (t fileTarget) rename(name string) error {
	if t.root == nil {
		return os.Rename(name, t.name)
	}
	return t.root.Rename(name, t.name)
}

func resolveWritePath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return physicalWritePath(abs)
}

func confineToWorkspace(path string) (fileTarget, error) {
	var ws *workspaceConfig
	if CurrentSandboxMode() != SandboxOff {
		ws = sbWorkspace.Load()
		if ws == nil {
			return fileTarget{}, fmt.Errorf("沙箱 workspace 未初始化，拒绝写入")
		}
		if ws.err != nil {
			return fileTarget{}, fmt.Errorf("沙箱 workspace 不可用: %w", ws.err)
		}
	}
	abs, err := resolveWritePath(path)
	if err != nil {
		return fileTarget{}, err
	}
	if ws == nil {
		return fileTarget{abs: abs, name: abs}, nil
	}
	base, err := physicalExistingPath(ws.path)
	if err != nil {
		return fileTarget{}, err
	}
	rel, err := filepath.Rel(base, abs)
	if err != nil || !filepath.IsLocal(rel) {
		return fileTarget{}, fmt.Errorf("拒绝写入 workspace 外的文件:%s", abs)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return fileTarget{}, err
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(ws.info, info) {
		root.Close()
		return fileTarget{}, fmt.Errorf("沙箱 workspace 已变更，拒绝写入")
	}
	return fileTarget{abs: abs, name: rel, root: root, ws: ws}, nil
}
