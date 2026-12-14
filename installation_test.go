package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestInstaller(t *testing.T) {
	home := filepath.Join(t.TempDir(), "test home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("go", "build", "-o", filepath.Join(home, "axoncode.exe"), ".").CombinedOutput(); err != nil {
			t.Fatalf("%s: %v", out, err)
		}
		cmd = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", runPowerShellInstaller)
		script, err := os.ReadFile("scripts/test-install.ps1")
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = strings.NewReader(string(script))
	} else {
		cmd = exec.Command("bash", "scripts/test-install.sh")
	}
	cmd.Env = append(os.Environ(), "PSModulePath=", "AXON_TEST_HOME="+home, "HOME="+home, "SOURCE=github", "AXONCODE_OWNER=", "AXONCODE_REPO=", "AXONCODE_PREFIX=", "AXONCODE_VERSION=", "AXONCODE_FROM_SOURCE=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
}
