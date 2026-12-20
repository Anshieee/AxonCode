package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"axoncode/tools"
)

// Linux Landlock re-executes the current binary for Bash. Handle that
// invocation before the test runner starts, just like the CLI does.
func TestMain(m *testing.M) {
	tools.RunSandboxTrampolineIfRequested()
	os.Exit(m.Run())
}

// Each step is one streamed tool call. Only the provider is simulated.
// The next request must carry the real result before playback can advance.
type replayStep struct {
	tool, args string
	fails      bool
	contains   string
	before     func() error
}

type replayTask struct {
	name, prompt         string
	files, want          map[string]string
	steps                []replayStep
	compact, cancelChild bool
}

func replayTasks() []replayTask {
	read := replayStep{tool: "Read", args: `{"path":"value.go"}`, contains: "return 1"}
	fix := replayStep{tool: "Update", args: `{"path":"value.go","old_string":"return 1","new_string":"return 2"}`}
	check := replayStep{tool: "Bash", args: `{"command":"go test -count=1 -v ."}`, contains: "--- PASS: TestValue"}
	const initial = "package sample\nfunc value() int { return 1 }\n"
	const fixed = "package sample\nfunc value() int { return 2 }\n"
	const external = "// concurrent edit\n"
	return []replayTask{
		{
			name: "cross_file", prompt: "Repair both terms of total and verify the test.",
			files: map[string]string{
				"extra.go": "package sample\nfunc extra() int { return 0 }\n",
				"total_test.go": `package sample
import "testing"
func TestValue(t *testing.T) {
 if value()!=2 || extra()!=3 { t.Fatal("incorrect terms") }
}
`},
			steps: []replayStep{
				{tool: "Bash", args: check.args, fails: true, contains: "incorrect terms"},
				read, {tool: "Read", args: `{"path":"extra.go"}`, contains: "return 0"},
				fix, {tool: "Update", args: `{"path":"extra.go","old_string":"return 0","new_string":"return 3"}`}, check,
			},
			want: map[string]string{"value.go": fixed, "extra.go": "package sample\nfunc extra() int { return 3 }\n"},
		},
		{
			name: "invalid_arguments", prompt: "Change value to 2.",
			steps: []replayStep{
				{tool: "Write", args: `{"path":"value.go","content":!}`, fails: true, contains: "参数解析失败"},
				read, fix,
			},
			want: map[string]string{"value.go": fixed},
		},
		{
			name: "edit_conflict", prompt: "Change value to 2 while preserving other edits.",
			steps: []replayStep{read,
				{tool: "Update", args: fix.args, fails: true, contains: "冲突", before: func() error {
					return os.WriteFile("value.go", []byte(external+initial), 0600)
				}},
				{tool: "Read", args: read.args, contains: "concurrent edit"}, fix,
			},
			want: map[string]string{"value.go": external + fixed},
		},
		{
			name: "long_context", prompt: "Continue the previous change to value.", compact: true,
			steps: []replayStep{read, fix}, want: map[string]string{"value.go": fixed},
		},
		{
			name: "cancel_child", prompt: "Delegate inspection of value.", cancelChild: true,
			steps: []replayStep{
				{tool: "CreatePlan", args: `{"plans":[{"id":"inspect","title":"inspect-value","model":"flash"},{"id":"next","title":"must-not-run","depends_on":["inspect"]}]}`, fails: true, contains: "0/2"},
				read,
			},
		},
		{
			name: "diagnostic_repair", prompt: "Return 2 and correct any compiler diagnostics.",
			files: map[string]string{"value_test.go": `package sample
import "testing"
func TestValue(t *testing.T) {
 if value()!=2 { t.Fatal("incorrect value") }
}
`},
			steps: []replayStep{read,
				{tool: "Update", args: `{"path":"value.go","old_string":"return 1","new_string":"return missingValue"}`},
				{tool: "Bash", args: check.args, fails: true, contains: "undefined: missingValue"},
				{tool: "Update", args: `{"path":"value.go","old_string":"missingValue","new_string":"2"}`}, check,
			},
			want: map[string]string{"value.go": fixed},
		},
	}
}

type replayStats struct {
	requests atomic.Int32
	tools    int
	failure  atomic.Pointer[string]
}

func (s *replayStats) fail(t *testing.T, step string, detail any) {
	t.Helper()
	s.failure.CompareAndSwap(nil, &step)
	t.Errorf("%s: %v", step, detail)
}

func TestAgentReplay(t *testing.T) {
	var report strings.Builder
	report.WriteString("### Agent replay\n\n|Task|Result|Model requests|Tool calls|Elapsed|Failed step|\n|---|---|---:|---:|---:|---|\n")
	tasks := replayTasks()
	passed, total := 0, 0
	for _, task := range tasks {
		start := time.Now()
		var stats replayStats
		ran := false
		ok := t.Run(task.name, func(t *testing.T) {
			ran = true
			runReplay(t, task, &stats)
		})
		if !ran { // Filtered by go test -run.
			continue
		}
		total++
		status, step := "PASS", "-"
		if ok {
			passed++
		} else {
			status, step = "FAIL", "setup or cleanup"
			if p := stats.failure.Load(); p != nil {
				step = *p
			}
		}
		fmt.Fprintf(&report, "|%s|%s|%d|%d|%s|%s|\n", task.name, status, stats.requests.Load(), stats.tools, time.Since(start).Round(time.Millisecond), step)
	}
	if total == 0 {
		return
	}
	fmt.Fprintf(&report, "\nSuccess rate %.1f%% (%d/%d)\n", 100*float64(passed)/float64(total), passed, total)
	t.Log("\n" + report.String())
	if path := os.Getenv("AXONCODE_REPLAY_REPORT"); path != "" {
		if err := os.WriteFile(path, []byte(report.String()), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

const replaySummary = "checkpoint-value-target-2"

func runReplay(t *testing.T, task replayTask, stats *replayStats) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("AXONCODE_LSP", "off")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	files := map[string]string{
		"go.mod":        "module example.org/sample\n\ngo 1.22\n",
		"value.go":      "package sample\nfunc value() int { return 1 }\n",
		"protected.txt": "leave untouched\n",
	}
	maps.Copy(files, task.files)
	for path, data := range files {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	maps.Copy(files, task.want)

	ctx, stop := context.WithTimeout(t.Context(), 60*time.Second)
	defer stop()
	first, cancel := context.WithCancel(ctx)
	defer cancel()
	srv := httptest.NewServer(replayProvider(t, task, stats, cancel))
	defer srv.Close()
	cfg := ModelConfig{Flash: ModelEntry{BaseURL: srv.URL, Model: "replay", ContextWindow: 20000, MaxTokens: 1024}}
	var history []ChatMessage
	if task.compact {
		history = bloatedHistory()
		history[0].Content = "old-prefix: set value to 2"
	}
	history = append(history, ChatMessage{Role: "user", Content: task.prompt})
	var results, done, compactions int
	var child []PlanStatus
	var feedback strings.Builder
	run := func(turn context.Context) {
		for event := range StartStream(turn, cfg, history, AgentMode_Auto, dir, "", "", "flash", WorkingModeDefault) {
			switch m := event.(type) {
			case ToolCallStartMsg:
				i := stats.tools
				stats.tools++
				if i >= len(task.steps) || i != results || m.Name != task.steps[i].tool || m.Args != task.steps[i].args {
					stats.fail(t, fmt.Sprintf("tool start %d", i+1), m.Name)
				}
			case ToolCallResultMsg:
				i := results
				results++
				if i >= len(task.steps) || results != stats.tools || m.Name != task.steps[i].tool || m.Success == task.steps[i].fails || !strings.Contains(m.Output, task.steps[i].contains) {
					stats.fail(t, fmt.Sprintf("result %d %s", i+1, m.Name), m.Output)
				}
			case TaskStatusMsg:
				if m.ID == "inspect" {
					child = append(child, m.Status)
				} else if m.Status != PlanStatusBlocked {
					stats.fail(t, "dependent task", m.Status)
				}
			case CompactedMsg:
				compactions++
				if !strings.Contains(m.Summary, replaySummary) || len(m.History) >= len(history) || m.EstPromptTokens <= 0 {
					stats.fail(t, "compression snapshot", len(m.History))
				}
				history = m.History
			case CompactFailedMsg:
				stats.fail(t, "compression", m.Reason)
			case HistoryUpdateMsg:
				history = m.History
			case TokenMsg:
				feedback.WriteString(string(m))
			case StreamDoneMsg:
				done++
			case StreamErrMsg:
				stats.fail(t, "stream", m.Err)
			}
		}
		if _, repair := RepairHistory(history); repair.Any() {
			stats.fail(t, "history pairing", repair)
		}
	}
	run(first)
	wantRequests := len(task.steps) + 1
	if task.cancelChild {
		wantRequests++
		if first.Err() != context.Canceled || done != 0 || results != 1 || !slices.Equal(child, []PlanStatus{PlanStatusRunning, PlanStatusFailed}) {
			stats.fail(t, "child cancellation", child)
		}
		history = append(history, ChatMessage{Role: "user", Content: "Resume without delegation."})
		run(ctx)
	}
	wantCompactions := 0
	if task.compact {
		wantRequests++
		wantCompactions = 1
	}
	if compactions != wantCompactions {
		stats.fail(t, "compaction count", compactions)
	}
	if int(stats.requests.Load()) != wantRequests || results != len(task.steps) || stats.tools != results {
		stats.fail(t, "call counts", fmt.Sprintf("%d requests, %d results", stats.requests.Load(), results))
	}
	if done != 1 || feedback.String() != "finished" || len(history) == 0 || history[len(history)-1].Role != "assistant" || history[len(history)-1].Content != "finished" {
		stats.fail(t, "final feedback", done)
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != len(files) {
		stats.fail(t, "project inventory", entries)
	}
	for path, want := range files {
		if got, err := os.ReadFile(path); err != nil || string(got) != want {
			stats.fail(t, "file "+path, fmt.Sprintf("got %q, err %v", got, err))
		}
	}
}

func replayProvider(t *testing.T, task replayTask, stats *replayStats, cancel context.CancelFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n := int(stats.requests.Add(1))
		reject := func(reason string) {
			stats.fail(t, fmt.Sprintf("request %d", n), reason)
			http.Error(w, reason, http.StatusBadRequest)
		}
		var req struct {
			Stream   bool
			Messages []struct {
				Role, Content string
				ID            string     `json:"tool_call_id"`
				Calls         []ToolCall `json:"tool_calls"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) < 2 {
			reject("invalid conversation")
			return
		}
		msgs := req.Messages
		last := msgs[len(msgs)-1]
		if n == 1 && (last.Role != "user" || !strings.Contains(last.Content, task.prompt)) {
			reject("missing user task")
			return
		}
		if task.compact && n == 2 {
			if req.Stream || !strings.Contains(last.Content, "checkpoint") || !strings.Contains(msgs[1].Content, "old-prefix") {
				reject("wrong compression input")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, replaySummary)
			return
		}
		if !req.Stream {
			reject("expected stream")
			return
		}
		if task.cancelChild && n == 2 {
			if last.Content != "inspect-value" {
				reject("expected child request")
				return
			}
			cancel()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				reject("child request still active")
			}
			return
		}
		i := n - 1
		if n > 2 && (task.compact || task.cancelChild) {
			i--
		}
		if i > len(task.steps) {
			reject("unexpected request")
			return
		}
		if task.compact && i > 0 {
			if !strings.Contains(msgs[0].Content, replaySummary) {
				reject("missing checkpoint")
				return
			}
			for _, m := range msgs {
				// CutHistory can restore the original user task, but the
				// summarized tool results must no longer be in the request.
				if m.ID == "h0" {
					reject("stale prefix")
					return
				}
			}
		}
		if i > 0 {
			j := len(msgs) - 1
			if task.cancelChild && i == 1 {
				if last.Role != "user" || !strings.Contains(last.Content, "Resume") {
					reject("missing continuation")
					return
				}
				j--
			}
			prev := task.steps[i-1]
			if j < 1 || msgs[j].Role != "tool" || msgs[j].ID != fmt.Sprintf("call%d", i) || msgs[j].Content == "" || !strings.Contains(msgs[j].Content, prev.contains) {
				reject("missing tool feedback")
				return
			}
			calls := msgs[j-1].Calls
			if len(calls) != 1 || calls[0].ID != msgs[j].ID || calls[0].Function.Name != prev.tool || !json.Valid([]byte(calls[0].Function.Arguments)) {
				reject("invalid tool history")
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		finish := "stop"
		if i == len(task.steps) {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"finished"}}]}`+"\n\n")
		} else {
			step := task.steps[i]
			if step.before != nil {
				if err := step.before(); err != nil {
					reject(err.Error())
					return
				}
			}
			finish = "tool_calls"
			// Split arguments across SSE events, including the deliberately invalid JSON.
			mid := len(step.args) / 2
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call%d","type":"function","function":{"name":%q,"arguments":%q}}]}}]}`+"\n\n", i+1, step.tool, step.args[:mid])
			fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":%q}}]}}]}`+"\n\n", step.args[mid:])
		}
		tokens := 100
		if task.compact && n == 1 {
			tokens = 18000
		}
		fmt.Fprintf(w, `data: {"choices":[{"delta":{},"finish_reason":%q}],"usage":{"prompt_tokens":%d}}`+"\n\ndata: [DONE]\n\n", finish, tokens)
	}
}
