// Package lsptest provides an isolated local installation for frontend tests.
package lsptest

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func MenuHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, key := range []string{"HOME", "USERPROFILE", "PATH"} {
		t.Setenv(key, home)
	}
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(strings.ToUpper(key), "AXONCODE_LSP") {
			t.Setenv(key, "")
		}
	}
	t.Setenv("JDTLS_HOME", "")
	platform := runtime.GOOS + "-" + runtime.GOARCH
	dir := filepath.Join(home, ".axoncode", "lsp", "clangd", platform)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	data := fmt.Sprintf(`{"schema":1,"server":"clangd","platform":%q,"active":"21.1.8-123","versions":{"21.1.8-123":{"version":"21.1.8"}}}`, platform)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}
