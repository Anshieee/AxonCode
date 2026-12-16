//go:build !windows

package lsp

import (
	"context"
	"os/exec"
)

func npmCommand(ctx context.Context, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "npm", args...)
}
