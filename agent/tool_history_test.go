package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"axoncode/tools"
)

func TestSubAgentAndExploreToolHistory(t *testing.T) {
	// 仅替换 Read 的执行函数,让两个真实循环都收到成功但无输出的结果。
	read := tools.Find("Read")

	for _, name := range []string{"subagent", "explore"} {
		t.Run(name, func(t *testing.T) {
			original := read.ExecuteContext
			t.Cleanup(func() { read.ExecuteContext = original })

			var requests, executions atomic.Int32
			read.ExecuteContext = func(context.Context, map[string]any) tools.ToolResult {
				executions.Add(1)
				return tools.ToolResult{Success: true}
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if requests.Add(1) == 1 {
					fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"abc","type":"function","function":{"name":"Read","arguments":"{}"}}]}}]}`+"\n\n")
					fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`+"\n\ndata: [DONE]\n\n")
					return
				}
				var req struct {
					Messages []struct {
						Role, Name string
						Content    json.RawMessage
						ID         string     `json:"tool_call_id"`
						Calls      []ToolCall `json:"tool_calls"`
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Errorf("decode history: %v", err)
				} else if n := len(req.Messages); n < 2 {
					t.Error("missing tool history")
				} else {
					call, result := req.Messages[n-2], req.Messages[n-1]
					if call.Role != "assistant" || len(call.Calls) != 1 || call.Calls[0].ID != "abc" {
						t.Errorf("missing assistant call: %+v", call)
					}
					if result.Role != "tool" || result.Name != "Read" || result.ID != "abc" || string(result.Content) != `""` {
						t.Errorf("expected empty Read response for abc, got role=%q name=%q id=%q content=%q", result.Role, result.Name, result.ID, result.Content)
					}
				}
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"finished"}}]}`+"\n\n")
				fmt.Fprint(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer srv.Close()

			entry := ModelEntry{BaseURL: srv.URL, Model: "test", ContextWindow: 65536, MaxTokens: 1024}
			var err error
			if name == "subagent" {
				err = runSubAgent(t.Context(), subAgentInput{Entry: entry, Mode: AgentMode_Auto, NodeTitle: "inspect"}).Err
			} else {
				_, err = runExplore(t.Context(), exploreInput{Entry: entry, Task: "inspect"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if requests.Load() != 2 || executions.Load() != 1 {
				t.Fatalf("got %d requests, %d executions", requests.Load(), executions.Load())
			}
		})
	}
}
