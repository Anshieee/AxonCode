package lsp

import (
	"strings"
	"testing"
)

func TestNpmBatchLine(t *testing.T) {
	line, err := npmBatchLine(`C:\Tools & Apps\npm.cmd`, []string{"--prefix", `D:\A & B\cache`})
	if err != nil || !strings.HasSuffix(line, `/C ""C:\Tools & Apps\npm.cmd" "--prefix" "D:\A & B\cache""`) {
		t.Fatal(line, err)
	}
	for _, s := range []string{"%PATH%", "quote\"", "a\nb"} {
		if _, err := npmBatchLine("npm.cmd", []string{s}); err == nil {
			t.Fatal(s)
		}
	}
}
