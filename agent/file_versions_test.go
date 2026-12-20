package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"axoncode/tools"
)

func TestFileVersionsReviewAndDiagnostics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example")
	ctx := tools.WithFileVersions(t.Context(), new(tools.FileVersions))
	write := mkTC("Write", fmt.Sprintf(`{"path":%q,"content":"mine"}`, path))
	update := mkTC("Update", `{"old_string":"a","new_string":"A"}`)
	calls := 0
	run := func(c context.Context, tc ToolCall, want bool) {
		t.Helper()
		last := path
		r := executeToolWithDiagnostics(c, tc, AgentMode_Review, &last, func(context.Context, string) string { calls++; return "" })
		if r.Success != want || !want && !strings.Contains(r.Output, "冲突") {
			t.Fatal(r)
		}
	}
	create, err := prepareFileReview(ctx, write, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	run(create, write, false)
	review, err := prepareFileReview(ctx, update, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("axy"), 0600); err != nil {
		t.Fatal(err)
	}
	run(review, update, false)
	run(ctx, write, false)
	if calls != 0 {
		t.Fatal("diagnostics after conflict")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "axy" {
		t.Fatal(string(data), err)
	}
	review, err = prepareFileReview(ctx, update, path)
	if err != nil {
		t.Fatal(err)
	}
	run(review, update, true)
	run(ctx, write, true)
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestFileVersionsAgentIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	a := tools.WithFileVersions(t.Context(), new(tools.FileVersions))
	b := tools.WithFileVersions(a, new(tools.FileVersions))
	read := mkTC("Read", fmt.Sprintf(`{"path":%q}`, path))
	write := mkTC("Write", fmt.Sprintf(`{"path":%q,"content":"new"}`, path))
	calls := 0
	diagnose := func(context.Context, string) string { calls++; return "" }
	for _, ctx := range []context.Context{a, b} {
		if r := executeToolWithDiagnostics(ctx, read, AgentMode_Auto, nil, diagnose); !r.Success {
			t.Fatal(r)
		}
	}
	if r := executeToolWithDiagnostics(b, write, AgentMode_Auto, nil, diagnose); !r.Success {
		t.Fatal(r)
	}
	if r := executeToolWithDiagnostics(a, write, AgentMode_Auto, nil, diagnose); r.Success || calls != 1 || !strings.Contains(r.Output, "冲突") {
		t.Fatal(r, calls)
	}
}
