package agent

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"axoncode/tools"
)

func TestOperationPolicy(t *testing.T) {
	for _, tt := range []struct {
		name, args string
		effect     tools.Effect
	}{
		{"Read", "{}", tools.Query},
		{"BashOutput", "{}", tools.Query},
		{"KillBash", "{}", tools.Modify},
		{"Remember", "{}", tools.Modify},
		{"Update", `{"edits":[],"dry_run":true}`, tools.Query},
		{"Update", `{"edits":[],"dry_run":false}`, tools.Modify},
		{"Update", `{"edits":[],"dry_run":"true"}`, tools.Unknown},
		{"CodeGraph", `{"op":"symbols"}`, tools.Query},
		{"CodeGraph", `{"op":" REINDEX "}`, tools.Modify},
		{"CodeGraph", `{"op":"new"}`, tools.Unknown},
		{"Workflow", `{"action":"list"}`, tools.Query},
		{"Workflow", `{"action":"create"}`, tools.Modify},
		{"Workflow", `{"action":" RUN "}`, tools.AlwaysConfirm},
		{"Workflow", `{"action":"list","Action":"run"}`, tools.Unknown},
		{"Workflow", `{}`, tools.Unknown},
		{"Workflow", `{"action":"other"}`, tools.Unknown},
	} {
		for _, mode := range []AgentMode{AgentMode_Plan, AgentMode_Review, AgentMode_Auto} {
			reviews := 0
			p := toolPolicy{mode: mode, emit: func(ev Event) { reviews++; ev.(ToolCallStartMsg).ReviewCh <- true }}
			_, err := p.authorize(t.Context(), mkTC(tt.name, tt.args), nil)
			allowed := tt.effect != tools.Unknown && (mode != AgentMode_Plan || tt.effect == tools.Query)
			want := 0
			if allowed && (tt.effect == tools.AlwaysConfirm || mode == AgentMode_Review && tt.effect == tools.Modify) {
				want = 1
			}
			if (err == nil) != allowed || reviews != want {
				t.Errorf("%s %s %s: err=%v reviews=%d, want allowed=%v reviews=%d", mode, tt.name, tt.args, err, reviews, allowed, want)
			}
		}
	}
}

func TestReviewCancellationAndMissingReviewer(t *testing.T) {
	var calls atomic.Int32
	old := tools.MCPTools()
	t.Cleanup(func() { tools.SetMCPTools(old) })
	tools.SetMCPTools([]tools.Tool{{Name: "external", Operation: tools.Mutation, Executor: func(map[string]any) tools.ToolResult {
		calls.Add(1)
		return tools.ToolResult{Success: true}
	}}})
	for _, answer := range []string{"missing", "cancel", "reject", "cancel-and-approve"} {
		ctx, cancel := context.WithCancel(t.Context())
		p := toolPolicy{mode: AgentMode_Review}
		if answer != "missing" {
			p.emit = func(ev Event) {
				reply := ev.(ToolCallStartMsg).ReviewCh
				if answer == "reject" {
					reply <- false
					return
				}
				cancel()
				if answer == "cancel-and-approve" {
					reply <- true
				}
			}
		}
		r := p.execute(ctx, mkTC("external", "{}"), nil, nil)
		cancel()
		if r.Success || calls.Load() != 0 {
			t.Fatalf("%s: %+v calls=%d", answer, r, calls.Load())
		}
	}
}

// Submit the same calls even when absent from the advertised tool list.
func TestPermissionsAcrossAgentLoops(t *testing.T) {
	original := tools.Tools
	tools.Tools = append(slices.Clone(original), tools.Tool{Name: "NewTool"})
	t.Cleanup(func() { tools.Tools = original })
	for _, tt := range []struct {
		entry   string
		mode    AgentMode
		want    []string
		reviews int
	}{
		{"main", AgentMode_Plan, []string{"Read", "Memory", "CodeGraph"}, 0},
		{"child", AgentMode_Plan, []string{"Read", "Memory", "CodeGraph"}, 0},
		{"explore", AgentMode_Plan, []string{"Read", "CodeGraph"}, 0},
		{"main", AgentMode_Review, []string{"Read", "Memory", "CodeGraph", "KillBash"}, 5},
		{"child", AgentMode_Review, []string{"Read", "Memory", "CodeGraph", "KillBash"}, 3},
	} {
		t.Run(tt.entry+"-"+string(tt.mode), func(t *testing.T) {
			var executed []string
			for _, name := range []string{"Read", "Memory", "CodeGraph", "KillBash", "NewTool"} {
				tools.Find(name).ExecuteContext = func(context.Context, map[string]any) tools.ToolResult {
					executed = append(executed, name)
					return tools.ToolResult{Output: "ok", Success: true}
				}
			}
			calls := []ToolCall{
				mkTC("Read", "{}"), mkTC("Memory", "{}"), mkTC("CodeGraph", `{"op":"symbols"}`),
				mkTC("KillBash", "{}"), mkTC("KillBash", "{}"), mkTC("CodeGraph", `{"op":"reindex"}`),
				mkTC("CodeGraph", `{"op":"future"}`), mkTC("NewTool", "{}"),
				mkTC("Remember", `{"scope":"project","content":"test"}`),
				mkTC("Workflow", `{"action":"create","saveAs":"demo","script":"test"}`),
			}
			var requests atomic.Int32
			url := sseServer(t, func(w http.ResponseWriter, flush func(), _ <-chan struct{}) {
				if requests.Add(1) == 1 {
					for i, c := range calls {
						fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":%d,"id":"c%d","type":"function","function":{"name":%q,"arguments":%q}}]}}]}`+"\n\n", i, i, c.Function.Name, c.Function.Arguments)
					}
					fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\n")
				} else {
					fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"finished"},"finish_reason":"stop"}]}`+"\n\n")
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
				flush()
			})
			entry := ModelEntry{BaseURL: url, Model: "test", ContextWindow: 65536, MaxTokens: 1024}
			workspace := t.TempDir()
			var replies []chan bool
			emit := func(ev Event) {
				switch m := ev.(type) {
				case ToolCallStartMsg:
					if m.ReviewCh == nil {
						return
					}
					if slices.Contains(replies, m.ReviewCh) {
						t.Fatal("approval channel reused")
					}
					replies = append(replies, m.ReviewCh)
					m.ReviewCh <- len(replies) == 1
				case ToolCallResultMsg:
					if (m.Name == "Remember" || m.Name == "Workflow") && m.Success {
						t.Errorf("unexpected persistence: %+v", m)
					}
				case StreamErrMsg:
					t.Fatal(m.Err)
				}
			}
			switch tt.entry {
			case "main":
				for ev := range StartStream(t.Context(), ModelConfig{Flash: entry}, []ChatMessage{{Role: "user", Content: "test"}}, tt.mode, workspace, "", "", "flash", WorkingModeDefault) {
					emit(ev)
				}
			case "child":
				if res := runSubAgent(t.Context(), subAgentInput{Entry: entry, Mode: tt.mode, Emit: emit, NodeTitle: "test"}); res.Err != nil {
					t.Fatal(res.Err)
				}
			case "explore":
				if _, err := runExplore(t.Context(), exploreInput{Entry: entry, Task: "test"}); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(executed, tt.want) || len(replies) != tt.reviews {
				t.Fatalf("executed=%v reviews=%d, want %v reviews=%d", executed, len(replies), tt.want, tt.reviews)
			}
		})
	}
}

func TestInvalidPreviewRejectedBeforeReview(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{`{"dry_run":false}`, "dry_run 仅用于 edits"},
		{`{"dry_run":"true"}`, "dry_run 必须为布尔值"},
		{`{"edits":[],"dry_run":"true"}`, "dry_run 必须为布尔值"},
	} {
		p := toolPolicy{mode: AgentMode_Review, emit: func(Event) { t.Fatal("unexpected review") }}
		_, err := p.authorize(t.Context(), mkTC("Update", tc.args), nil)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.args, err, tc.want)
		}
	}
}
