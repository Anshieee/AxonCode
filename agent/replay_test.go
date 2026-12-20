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

type replayKind int

const (
	replayTool replayKind = iota
	replayCompress
	replayCancelChild
	replayFinish
)

// Each step consumes one HTTP request. A tool response must make it back
// to the provider before the next main agent step can advance.
type replayStep struct {
	kind        replayKind
	tool, args  string
	historyArgs string
	fails       bool
	contains    string
	before      func() error
}

type replayTask struct {
	name, prompt string
	files, want  map[string]string
	steps        []replayStep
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
				{tool: "Write", args: `{"path":"value.go","content":!}`, fails: true, contains: "参数解析失败",
					historyArgs: `{"_raw":"{\"path\":\"value.go\",\"content\":!}"}`},
				{tool: "Update", args: `{"path":"value.go","old_string":"return 1","new_string":2}`, fails: true, contains: "请提供字符串 new_string"},
				{tool: "Read", args: `{"path":"value.go"`, fails: true, contains: "参数解析失败", historyArgs: read.args},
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
			name: "long_context", prompt: "Continue the previous change to value.",
			steps: []replayStep{read, {kind: replayCompress}, fix}, want: map[string]string{"value.go": fixed},
		},
		{
			name: "cancel_child", prompt: "Delegate inspection of value.",
			steps: []replayStep{
				{tool: "CreatePlan", args: `{"plans":[{"id":"inspect","title":"inspect-value","model":"flash"},{"id":"next","title":"must-not-run","depends_on":["inspect"]}]}`, fails: true, contains: "0/2"},
				{kind: replayCancelChild},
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

// The last result alone exceeds the 3,000-token retention budget. The five
// earlier pairs belong in the summary, and the latest pair must survive.
func replayHistory() []ChatMessage {
	history := []ChatMessage{{Role: "user", Content: "old-prefix: set value to 2"}}
	for _, id := range []string{"h0", "h1", "h2", "h3", "h4", "recent"} {
		content := "earlier test output"
		if id == "recent" {
			content = strings.Repeat("coverage line 42 passed\n", 900)
		}
		history = append(history, asstCall(id, "Bash", `{"command":"go test"}`), toolMsg(id, "Bash", content))
	}
	return history
}

func replayTools(steps []replayStep) []replayStep {
	var calls []replayStep
	for _, step := range steps {
		if step.kind == replayTool {
			calls = append(calls, step)
		}
	}
	return calls
}

func runReplay(t *testing.T, task replayTask, stats *replayStats) {
	dir := t.TempDir()
	t.Chdir(dir)
	tools.SetSandboxWorkspace(dir)
	t.Cleanup(func() { tools.SetSandboxWorkspace("") })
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
	calls := replayTools(task.steps)
	task.steps = append(task.steps, replayStep{kind: replayFinish})
	srv := httptest.NewServer(replayProvider(t, task, stats, cancel))
	defer srv.Close()
	cfg := ModelConfig{Flash: ModelEntry{BaseURL: srv.URL, Model: "replay", ContextWindow: 20000, MaxTokens: 1024}}
	var history []ChatMessage
	wantCompactions := 0
	cancelChild := false
	for _, step := range task.steps {
		switch step.kind {
		case replayCompress:
			wantCompactions++
			history = replayHistory()
		case replayCancelChild:
			cancelChild = true
		}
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
				if i >= len(calls) || i != results || m.Name != calls[i].tool || m.Args != calls[i].args {
					stats.fail(t, fmt.Sprintf("tool start %d", i+1), m.Name)
				}
			case ToolCallResultMsg:
				i := results
				results++
				if i >= len(calls) || results != stats.tools || m.Name != calls[i].tool || m.Success == calls[i].fails || !strings.Contains(m.Output, calls[i].contains) {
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
	if cancelChild {
		if first.Err() != context.Canceled || done != 0 || results != 1 || !slices.Equal(child, []PlanStatus{PlanStatusRunning, PlanStatusFailed}) {
			stats.fail(t, "child cancellation", child)
		}
		history = append(history, ChatMessage{Role: "user", Content: "Resume without delegation."})
		run(ctx)
	}
	if compactions != wantCompactions {
		stats.fail(t, "compaction count", compactions)
	}
	if int(stats.requests.Load()) != len(task.steps) || results != len(calls) || stats.tools != results {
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

type replayMessage struct {
	Role, Content string
	ID            string     `json:"tool_call_id"`
	Calls         []ToolCall `json:"tool_calls"`
}

// Check both sides of every pair. CutHistory may restore the user's
// original prompt, so comparing the full message prefix would be incorrect.
func hasReplayPairs(msgs []replayMessage, want ...string) bool {
	var calls, results []string
	for _, m := range msgs {
		for _, call := range m.Calls {
			calls = append(calls, call.ID)
		}
		if m.Role == "tool" {
			results = append(results, m.ID)
		}
	}
	return slices.Equal(calls, want) && slices.Equal(results, want)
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
			Messages []replayMessage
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
		if n > len(task.steps) {
			reject("unexpected request")
			return
		}
		step := task.steps[n-1]
		prior := task.steps[:n-1]
		if step.kind == replayCompress {
			if req.Stream || !strings.Contains(last.Content, "checkpoint") || !strings.Contains(msgs[1].Content, "old-prefix") ||
				!hasReplayPairs(msgs, "h0", "h1", "h2", "h3", "h4") {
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
		if step.kind == replayCancelChild {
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
		previous := replayTools(prior)
		i := len(previous)
		if slices.ContainsFunc(prior, func(s replayStep) bool { return s.kind == replayCompress }) {
			if !strings.Contains(msgs[0].Content, replaySummary) {
				reject("missing checkpoint")
				return
			}
			want := []string{"recent"}
			for k := range previous {
				want = append(want, fmt.Sprintf("call%d", k+1))
			}
			if !hasReplayPairs(msgs, want...) {
				reject("wrong history retained after compression")
				return
			}
		}
		if i > 0 {
			j := len(msgs) - 1
			if prior[len(prior)-1].kind == replayCancelChild {
				if last.Role != "user" || !strings.Contains(last.Content, "Resume") {
					reject("missing continuation")
					return
				}
				j--
			}
			prev := previous[i-1]
			if j < 1 || msgs[j].Role != "tool" || msgs[j].ID != fmt.Sprintf("call%d", i) || msgs[j].Content == "" || !strings.Contains(msgs[j].Content, prev.contains) {
				reject("missing tool feedback")
				return
			}
			calls := msgs[j-1].Calls
			wantArgs := prev.historyArgs
			if wantArgs == "" {
				wantArgs = prev.args
			}
			if len(calls) != 1 || calls[0].ID != msgs[j].ID || calls[0].Function.Name != prev.tool || calls[0].Function.Arguments != wantArgs || !json.Valid([]byte(calls[0].Function.Arguments)) {
				reject("invalid tool history")
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		finish := "stop"
		if step.kind == replayFinish {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"finished"}}]}`+"\n\n")
		} else {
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
		if n < len(task.steps) && task.steps[n].kind == replayCompress {
			tokens = 18000
		}
		fmt.Fprintf(w, `data: {"choices":[{"delta":{},"finish_reason":%q}],"usage":{"prompt_tokens":%d}}`+"\n\ndata: [DONE]\n\n", finish, tokens)
	}
}
