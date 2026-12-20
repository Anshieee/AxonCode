package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"axoncode/tools"
)

func TestBatchUpdateDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, source     string
		preview, success bool
		want             int
	}{
		{"preview", "ab", true, true, 0},
		{"commit", "ab", false, true, 1},
		{"no match", "ax", false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "file.txt")
			tools.SetSandboxWorkspace(filepath.Dir(path))
			t.Cleanup(func() { tools.SetSandboxWorkspace("") })
			if err := os.WriteFile(path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			diagnose := func(_ context.Context, p string) string {
				calls++
				data, err := os.ReadFile(p)
				if err != nil || p != path || string(data) != "cd" {
					t.Fatalf("diagnostics before commit: %s %q %v", p, data, err)
				}
				return ""
			}
			raw := fmt.Sprintf(`{"path":%q,"dry_run":%t,"edits":[{"old_string":"a","new_string":"c"},{"old_string":"b","new_string":"d"}]}`, path, tc.preview)
			r := executeToolWithDiagnostics(t.Context(), mkTC("Update", raw), AgentMode_Auto, nil, diagnose)
			if r.Success != tc.success || calls != tc.want {
				t.Fatalf("%+v: %d diagnostics, %s", tc, calls, r.Output)
			}
		})
	}
}
