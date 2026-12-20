//go:build !windows

package tools

import (
	"os"
	"path/filepath"
)

func createRootTemp(root *os.Root, dir, leaf string) (*os.File, error) {
	return root.OpenFile(filepath.Join(dir, leaf), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
}
