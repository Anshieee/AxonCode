package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestBatchUpdateDiagnostics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(path, []byte("ab"), 0600); err != nil {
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
	for _, tc := range []struct {
		preview, success bool
		want             int
	}{{true, true, 0}, {false, true, 1}, {false, false, 1}} {
		raw := fmt.Sprintf(`{"path":%q,"dry_run":%t,"edits":[{"old_string":"a","new_string":"c"},{"old_string":"b","new_string":"d"}]}`, path, tc.preview)
		r := executeToolWithDiagnostics(t.Context(), mkTC("Update", raw), AgentMode_Auto, nil, diagnose)
		if r.Success != tc.success || calls != tc.want {
			t.Fatalf("%+v: %d diagnostics, %s", tc, calls, r.Output)
		}
	}
}
