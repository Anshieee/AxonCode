//go:build !windows

package tools

import "path/filepath"

func physicalExistingPath(path string) (string, error) { return filepath.EvalSymlinks(path) }
