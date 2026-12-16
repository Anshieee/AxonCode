package main

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"axoncode/tools"
	"github.com/sourcegraph/jsonrpc2"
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
		{"doctor --probe unknown", 2, "unknown server"},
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

// Re-exec the test binary as both the CLI and the selected stdio server.
// Linux native isolation may re-exec it a third time as a Landlock trampoline.
func TestMain(m *testing.M) {
	if marker := os.Getenv("AXONCODE_TEST_DOCTOR_MARKER"); marker != "" {
		tools.RunSandboxTrampolineIfRequested()
		if len(os.Args) > 1 && os.Args[1] == "lsp" {
			main()
			return
		}
		os.Exit(doctorServer(marker))
	}
	os.Exit(m.Run())
}

func doctorServer(marker string) int {
	dir, err := os.Getwd()
	if err != nil || os.WriteFile(marker, []byte(dir), 0600) != nil {
		return 1
	}
	codec := jsonrpc2.VSCodeObjectCodec{}
	in := bufio.NewReader(os.Stdin)
	for _, method := range []string{"initialize", "initialized", "shutdown", "exit"} {
		var req struct {
			ID     json.RawMessage
			Method string
		}
		if codec.ReadObject(in, &req) != nil || req.Method != method {
			return 1
		}
		if req.ID == nil {
			continue
		}
		var result any
		if method == "initialize" {
			result = map[string]any{"capabilities": struct{}{}}
		}
		if codec.WriteObject(os.Stdout, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result}) != nil {
			return 1
		}
	}
	return 0
}

func TestDoctorNativeIsolation(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	project, home := t.TempDir(), t.TempDir()
	marker := filepath.Join(home, "server-cwd")
	for name, content := range map[string]string{"go.mod": "module sentinel", "sentinel.go": "package sentinel"} {
		if err := os.WriteFile(filepath.Join(project, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AXONCODE_LSP", "auto")
	t.Setenv("AXONCODE_LSP_GOPLS", exe)
	t.Setenv("AXONCODE_TEST_DOCTOR_MARKER", marker)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), exe, append([]string{"lsp", "doctor"}, args...)...)
		cmd.Dir = project
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	if out := run(); !strings.Contains(out, "found "+exe) || !strings.Contains(out, "go.mod") {
		t.Fatal(out)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("default doctor launched a server", err)
	}
	out := run("--probe", "gopls")
	if !strings.Contains(out, "gopls: available") || strings.Contains(out, "go.mod") || strings.Contains(out, "sentinel.go") || strings.Contains(out, project) {
		t.Fatal(out)
	}
	cwd, err := os.ReadFile(marker)
	if err != nil || !strings.HasPrefix(filepath.Base(string(cwd)), "axoncode-lsp-probe-") || strings.HasPrefix(string(cwd), project) {
		t.Fatal(string(cwd), err)
	}
	if _, err := os.Stat(string(cwd)); !os.IsNotExist(err) {
		t.Fatal("probe directory remains", err)
	}
}
