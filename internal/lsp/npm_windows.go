package lsp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

func npmCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "npm", args...)
	if cmd.Err != nil {
		return cmd
	}
	switch strings.ToLower(filepath.Ext(cmd.Path)) {
	case ".cmd", ".bat":
	default:
		return cmd // native shim (e.g. Volta)
	}
	cli := filepath.Join(filepath.Dir(cmd.Path), "node_modules", "npm", "bin", "npm-cli.js")
	if f, err := os.Stat(cli); err == nil && f.Mode().IsRegular() {
		return exec.CommandContext(ctx, "node", append([]string{cli}, args...)...)
	}
	// Preserve the shim's own dispatch. Use cmd's raw /S quoting, disable
	// AutoRun and delayed expansion, and reject percent expansion entirely.
	line, err := npmBatchLine(cmd.Path, args)
	if err != nil {
		cmd.Err = err
		return cmd
	}
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	if !filepath.IsAbs(shell) {
		cmd.Err = errors.New("missing SystemRoot")
		return cmd
	}
	cmd = exec.CommandContext(ctx, shell)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
	return cmd
}

func npmBatchLine(path string, args []string) (string, error) {
	parts := append([]string{path}, args...)
	for i, arg := range parts {
		if strings.ContainsAny(arg, "\x00\r\n\"%") {
			return "", errors.New("unsafe argument for npm batch shim")
		}
		parts[i] = `"` + arg + `"`
	}
	return `cmd.exe /D /V:OFF /S /C "` + strings.Join(parts, " ") + `"`, nil
}
