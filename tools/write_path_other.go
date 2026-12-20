//go:build !windows

package tools

import "path/filepath"

func aliasKey(abs string) string { return versionKey(abs) }

func physicalExistingPath(path string) (string, error) { return filepath.EvalSymlinks(path) }
