package main

import (
	"os"
	"strings"
	"testing"
)

func TestLSPDoctorCLI(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("AXONCODE_LSP", "off")
	if err := os.WriteFile("go.mod", []byte("module sentinel"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args string
		code int
		want string
	}{
		{"doctor", 0, "path-only"},
		{"doctor --probe", 2, "Usage"},
		{"doctor --probe unknown", 2, "Usage"},
		{"doctor --probe gopls clangd", 2, "Usage"},
		{"doctor --probe gopls", 1, "disabled"},
	} {
		var out strings.Builder
		code := runLSP(strings.Fields(tc.args), &out, &out)
		if code != tc.code || !strings.Contains(out.String(), tc.want) || (tc.code != 0 && strings.Contains(out.String(), "go.mod")) {
			t.Fatal(tc.args, code, out.String())
		}
	}
}
