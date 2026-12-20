//go:build linux || darwin

package tools

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Use only the explicit workspace grant, even when both directories live under /tmp.
func testNativeWriteBoundary(t *testing.T, launch nativeLauncher) {
	t.Helper()
	workspace := filepath.Join(t.TempDir(), "work:引号\"=\\\n")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	run := func(command string) error {
		t.Helper()
		cmd, err := launch(command, cwd, []string{workspace})
		if err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Environ(), "WORKSPACE="+workspace)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("%s: %s", command, out)
		}
		return err
	}
	if err := run("echo ok > \"$WORKSPACE/inside\""); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(workspace, "inside")); err != nil || string(data) != "ok\n" {
		t.Fatal(string(data), err)
	}
	if err := run("echo bad > outside"); err == nil {
		t.Fatal("cwd became writable")
	}
	if _, err := os.Stat(filepath.Join(cwd, "outside")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestNativePolicyIndependentOfCwd(t *testing.T) {
	defer sbWorkspace.Store(sbWorkspace.Load())
	SetSandboxWorkspace(t.TempDir())
	ws, err := filepath.EvalSymlinks(sbWorkspace.Load())
	if err != nil {
		t.Fatal(err)
	}
	orig := nativeBackend
	defer func() { nativeBackend = orig }()
	var first []string
	nativeBackend = func() (nativeLauncher, error) {
		return func(command, cwd string, roots []string) (*exec.Cmd, error) {
			if !slices.Contains(roots, ws) || slices.Contains(roots, cwd) {
				t.Fatalf("cwd %q, roots %q", cwd, roots)
			}
			if first == nil {
				first = roots
			} else if !slices.Equal(first, roots) {
				t.Fatalf("roots changed: %q vs %q", first, roots)
			}
			return plainShellCmd(command, cwd), nil
		}, nil
	}
	for range 2 {
		cwd, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		cmd, err := nativeShellCmd(":", cwd)
		if err != nil || cmd.Dir != cwd {
			t.Fatalf("cwd %q: %v", cwd, err)
		}
	}
}

func TestNativeInitializationFailure(t *testing.T) {
	orig := nativeBackend
	defer func() { nativeBackend = orig }()
	defer SetSandboxMode(CurrentSandboxMode())
	SetSandboxMode(SandboxNative)
	failure := errors.New("simulated sandbox initialization failure")
	dir := t.TempDir()
	for _, probe := range []bool{true, false} {
		nativeBackend = func() (nativeLauncher, error) {
			if probe {
				return nil, failure
			}
			return func(string, string, []string) (*exec.Cmd, error) { return nil, failure }, nil
		}
		for _, bg := range []bool{false, true} {
			r := RunCommand(map[string]any{"command": "echo ran > marker", "cwd": dir, "run_in_background": bg})
			if r.Success || !strings.Contains(r.Output, failure.Error()) {
				t.Fatal(r)
			}
		}
		if err := lspCommand(SandboxNative, dir, "/bin/true").Run(); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "marker")); !os.IsNotExist(err) {
			t.Fatalf("command ran: %v", err)
		}
	}
	SetSandboxMode(SandboxOff)
	if r := RunCommand(map[string]any{"command": "echo ok > marker", "cwd": dir}); !r.Success {
		t.Fatal(r)
	}
	if _, err := os.Stat(filepath.Join(dir, "marker")); err != nil {
		t.Fatal(err)
	}
}
