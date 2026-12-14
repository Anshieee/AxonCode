package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"axoncode/internal/distribution"
)

// Embed the installers so updates never execute a script fetched from a moving branch.
//
//go:embed scripts/install.ps1
var windowsInstaller string

//go:embed scripts/install.sh
var unixInstaller string

const runPowerShellInstaller = `$ErrorActionPreference='Stop'; $reader=[IO.StreamReader]::new([Console]::OpenStandardInput(),[Text.Encoding]::UTF8); & ([scriptblock]::Create($reader.ReadToEnd()))`

func manageInstallation(args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: axoncode %s", args[0])
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	if _, err = os.Stat(exe + ".managed"); err != nil {
		return fmt.Errorf("此文件未由安装脚本管理，请使用原安装方式更新或卸载 %s", exe)
	}
	if args[0] == "uninstall" {
		return uninstall(exe)
	}
	owner, repo, ok := strings.Cut(distribution.Repository, "/")
	if !ok {
		return fmt.Errorf("invalid release repository")
	}
	prefix := filepath.Dir(exe)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", runPowerShellInstaller)
		cmd.Stdin = strings.NewReader(windowsInstaller)
	} else {
		if filepath.Base(prefix) != "bin" {
			return fmt.Errorf("unexpected installation path %s", exe)
		}
		prefix = filepath.Dir(prefix)
		cmd = exec.Command("bash", "-s")
		cmd.Stdin = strings.NewReader(strings.ReplaceAll(unixInstaller, "\r\n", "\n"))
	}
	cmd.Env = append(os.Environ(), "PSModulePath=", "AXONCODE_OWNER="+owner, "AXONCODE_REPO="+repo, "AXONCODE_PREFIX="+prefix, "SOURCE="+distribution.Source(), "AXONCODE_VERSION=", "AXONCODE_FROM_SOURCE=")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func uninstall(exe string) error {
	if runtime.GOOS == "windows" {
		// The running image can be renamed but cannot be deleted until we exit.
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `
$ErrorActionPreference='Stop'
$file=$env:AXON_UNINSTALL_FILE
$dir=Split-Path -LiteralPath $file
if (Test-Path -LiteralPath "$file.path-added") {
    $path=[Environment]::GetEnvironmentVariable('Path','User')
    $remaining=($path -split ';' | Where-Object { $_ -ne $dir }) -join ';'
    [Environment]::SetEnvironmentVariable('Path',$remaining,'User')
    Remove-Item -LiteralPath "$file.path-added"
}
if (Test-Path -LiteralPath "$file.bak") { Remove-Item -LiteralPath "$file.bak" }
$old="$file."+[guid]::NewGuid()+".old"
Move-Item -LiteralPath $file -Destination $old
$env:AXON_OLD_IMAGE=$old
Start-Process -WindowStyle Hidden -FilePath powershell.exe -ArgumentList '-NoProfile -NonInteractive -Command "Wait-Process -Id $env:AXON_PARENT -ErrorAction SilentlyContinue; Remove-Item -LiteralPath $env:AXON_OLD_IMAGE"'
`)
		cmd.Env = append(os.Environ(), "PSModulePath=", "AXON_UNINSTALL_FILE="+exe, fmt.Sprintf("AXON_PARENT=%d", os.Getpid()))
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	} else if err := os.Remove(exe); err != nil {
		return err
	}
	if err := os.Remove(exe + ".managed"); err != nil {
		return err
	}
	fmt.Println("已卸载 AxonCode，配置和会话保留在 ~/.axoncode")
	return nil
}
