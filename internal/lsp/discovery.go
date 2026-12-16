package lsp

import (
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Only the user's environment selects executables. Never interpret a project
// file as a command or assume an editor or its extensions are installed.
func executableKey(server string) string {
	return "AXONCODE_LSP_" + strings.ToUpper(strings.ReplaceAll(server, "-", "_"))
}

// Resolve returns an executable path, not a shell command. An explicit but
// invalid override should be visible rather than silently selecting another binary.
func Resolve(server string) (string, error) {
	key := executableKey(server)
	cmd := os.Getenv(key)
	if cmd != "" {
		if !filepath.IsAbs(cmd) {
			return "", fmt.Errorf("%s must be an absolute executable path", key)
		}
	} else if home := os.Getenv("JDTLS_HOME"); server == "jdtls" && home != "" {
		if !filepath.IsAbs(home) {
			return "", fmt.Errorf("JDTLS_HOME must be an absolute directory")
		}
		cmd = filepath.Join(home, "bin", "jdtls")
	} else {
		cmd = server
	}
	exe, err := exec.LookPath(cmd)
	if err != nil || !filepath.IsAbs(exe) {
		if cmd != server {
			return "", fmt.Errorf("not found at %s", cmd)
		}
		if r, ok := registry[server]; ok {
			if path := r.managed(); path != "" {
				return path, nil
			}
		}
		return "", fmt.Errorf("not found on PATH")
	}
	return exe, nil
}

// Doctor checks discovery only. A server handshake can execute project build
// tools, so it must not be a side effect of inspecting the installation.
func Doctor(w io.Writer) {
	mode := os.Getenv("AXONCODE_LSP")
	if mode == "" {
		mode = "auto"
	}
	fmt.Fprintf(w, "AXONCODE_LSP=%s  (path-only, servers are optional. Use lsp doctor --probe <server> to test a handshake)\n", mode)
	exts := map[string][]string{}
	for ext, lang := range languages {
		exts[lang.server] = append(exts[lang.server], ext)
	}
	for _, server := range slices.Sorted(maps.Keys(exts)) {
		slices.Sort(exts[server])
		path, err := Resolve(server)
		if err != nil {
			path = err.Error()
		} else {
			path = "found " + path
		}
		fmt.Fprintf(w, "%-28s %-25s %s  (%s)\n", server, strings.Join(exts[server], " "), path, executableKey(server))
	}
}
