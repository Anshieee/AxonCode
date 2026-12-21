package agent

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"axoncode/tools"
)

func TestFileVersionsReviewAndDiagnostics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example")
	tools.SetSandboxWorkspace(filepath.Dir(path))
	t.Cleanup(func() { tools.SetSandboxWorkspace("") })
	ctx := tools.WithFileVersions(t.Context(), new(tools.FileVersions))
	write := mkTC("Write", fmt.Sprintf(`{"path":%q,"content":"mine"}`, path))
	update := mkTC("Update", `{"old_string":"a","new_string":"A"}`)
	calls := 0
	run := func(tc ToolCall, change string, want bool) {
		t.Helper()
		last := path
		policy := toolPolicy{mode: AgentMode_Review, emit: func(ev Event) {
			msg := ev.(ToolCallStartMsg)
			if change != "" {
				if err := os.WriteFile(path, []byte(change), 0600); err != nil {
					t.Fatal(err)
				}
			}
			msg.ReviewCh <- true
		}}
		r := policy.execute(ctx, tc, &last, func(context.Context, string) string { calls++; return "" })
		if r.Success != want || !want && !strings.Contains(r.Output, "冲突") {
			t.Fatal(r)
		}
	}
	run(write, "abc", false)
	run(update, "axy", false)
	if r := executeTool(ctx, write, AgentMode_Auto, nil); r.Success || !strings.Contains(r.Output, "冲突") {
		t.Fatal(r)
	}
	if calls != 0 {
		t.Fatal("diagnostics after conflict")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "axy" {
		t.Fatal(string(data), err)
	}
	run(update, "", true)
	run(write, "", true)
	if calls != 2 {
		t.Fatal(calls)
	}
}

func TestFileVersionsAgentIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example")
	tools.SetSandboxWorkspace(filepath.Dir(path))
	t.Cleanup(func() { tools.SetSandboxWorkspace("") })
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

func TestFileVersionsRejectedReview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "example")
	tools.SetSandboxWorkspace(filepath.Dir(path))
	t.Cleanup(func() { tools.SetSandboxWorkspace("") })
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	args := fmt.Sprintf(`{"path":%q,"old_string":"old","new_string":"new"}`, path)
	var calls atomic.Int32
	url := sseServer(t, func(w http.ResponseWriter, flush func(), _ <-chan struct{}) {
		if calls.Add(1) == 1 {
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"Update","arguments":%q}}]}}]}`+"\n\n", args)
			fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
		} else {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"done"},"finish_reason":"stop"}]}`+"\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flush()
	})
	ctx := tools.WithFileVersions(t.Context(), new(tools.FileVersions))
	cfg := ModelConfig{Flash: ModelEntry{Model: "mock", BaseURL: url}}
	rejected := false
	for ev := range StartStream(ctx, cfg, []ChatMessage{{Role: "user", Content: "edit"}}, AgentMode_Review, filepath.Dir(path), "", "", "flash", WorkingModeDefault) {
		switch msg := ev.(type) {
		case ToolCallStartMsg:
			if msg.ReviewCh == nil {
				t.Fatal("missing review")
			}
			msg.ReviewCh <- false
			rejected = true
		case StreamErrMsg:
			t.Fatal(msg.Err)
		}
	}
	if !rejected {
		t.Fatal("no approval requested")
	}
	// A rejected Update must not grant permission to overwrite an unread file.
	r := tools.Find("Write").ExecuteContext(ctx, map[string]any{"path": path, "content": "blind"})
	if r.Success || !strings.Contains(r.Output, "冲突") {
		t.Fatal(r)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
		t.Fatal(string(data), err)
	}
}

func TestPlanPreviewPreservesWriteGuard(t *testing.T) {
	dir := t.TempDir()
	tools.SetSandboxWorkspace(dir)
	t.Cleanup(func() { tools.SetSandboxWorkspace("") })
	for _, name := range []string{"unread", "stale", "current"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			ctx := tools.WithFileVersions(t.Context(), new(tools.FileVersions))
			put := func(data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			put("abc")
			if name != "unread" {
				if r := executeTool(ctx, mkTC("Read", fmt.Sprintf(`{"path":%q}`, path)), AgentMode_Plan, nil); !r.Success {
					t.Fatal(r)
				}
			}
			if name == "stale" {
				put("abc xyz")
			}
			preview := mkTC("Update", fmt.Sprintf(`{"path":%q,"edits":[{"old_string":"a","new_string":"A"}],"dry_run":true}`, path))
			if r := executeTool(ctx, preview, AgentMode_Plan, nil); !r.Success {
				t.Fatal(r)
			}
			write := mkTC("Write", fmt.Sprintf(`{"path":%q,"content":"mine"}`, path))
			r := executeTool(ctx, write, AgentMode_Auto, nil)
			if r.Success != (name == "current") || !r.Success && !strings.Contains(r.Output, "冲突") {
				t.Fatal(r)
			}
		})
	}
}
