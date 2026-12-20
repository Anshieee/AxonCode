package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"axoncode/agent"
	"axoncode/session"
	"axoncode/tools"
)

func TestFileVersionsRunnerScope(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	workspace := t.TempDir()
	tools.SetSandboxWorkspace(workspace)
	t.Cleanup(func() { tools.SetSandboxWorkspace("") })
	manager := func() *session.Manager {
		s, err := session.New(workspace)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, change := range []string{"same", "conversation", "workspace", "manager"} {
		t.Run(change, func(t *testing.T) {
			path := filepath.Join(workspace, change)
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			r := New(Options{})
			req := Request{Workspace: workspace, Session: manager()}
			run := func(name string) tools.ToolResult {
				t.Helper()
				var result tools.ToolResult
				turn, err := r.start(t.Context(), req, func(ctx context.Context) <-chan agent.Event {
					result = tools.Find(name).ExecuteContext(ctx, map[string]any{"path": path, "content": "new"})
					events := make(chan agent.Event, 1)
					events <- agent.StreamDoneMsg{}
					close(events)
					return events
				})
				if err != nil {
					t.Fatal(err)
				}
				for ev := range turn.Events() {
					if failure, ok := ev.Message.(agent.StreamErrMsg); ok {
						t.Fatal(failure.Err)
					}
				}
				return result
			}
			if res := run("Read"); !res.Success {
				t.Fatal(res)
			}
			switch change {
			case "conversation":
				if _, err := req.Session.NewConversation(); err != nil {
					t.Fatal(err)
				}
			case "workspace":
				req.Workspace = t.TempDir()
			case "manager":
				req.Session = manager()
			}
			if res := run("Write"); res.Success != (change == "same") {
				t.Fatal(res)
			}
		})
	}
}
