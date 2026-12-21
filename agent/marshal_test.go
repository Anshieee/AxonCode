package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestMarshalAssistantEmptyContentEmitsEmptyString 防止回归:
// 模型只输出 reasoning_content 时,assistant 消息序列化必须含 content 字段(哪怕空字符串),
// 否则 DeepSeek API 会 400 "Invalid assistant message: content or tool_calls must be set"。
func TestMarshalAssistantEmptyContentEmitsEmptyString(t *testing.T) {
	m := ChatMessage{
		Role:             "assistant",
		Content:          "",
		ReasoningContent: "internal thoughts...",
		ToolCalls:        nil,
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal err: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"content":""`) {
		t.Errorf("expected content field present (empty string), got: %s", s)
	}
}

// TestMarshalAssistantWithToolCallsOmitsContentOK:
// 有 tool_calls 时不需要 content,空 content 仍可省略(omitempty 生效)。
func TestMarshalAssistantWithToolCallsOmitsContentOK(t *testing.T) {
	m := ChatMessage{
		Role:    "assistant",
		Content: "",
		ToolCalls: []ToolCall{
			{ID: "call_1", Type: "function", Function: ToolCallFunc{Name: "Read"}},
		},
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal err: %v", err)
	}
	s := string(b)
	if strings.Contains(s, `"content"`) {
		t.Errorf("assistant with tool_calls and empty content shouldn't emit content, got: %s", s)
	}
	if !strings.Contains(s, `"tool_calls"`) {
		t.Errorf("expected tool_calls present, got: %s", s)
	}
}

func TestMarshalToolMessageContent(t *testing.T) {
	for _, output := range []string{"", "匹配结果"} {
		assertToolResultJSON(t, ChatMessage{Role: "tool", ToolCallID: "abc", Content: output}, "abc", output)
	}
}

func assertToolResultJSON(t *testing.T, msg ChatMessage, id, output string) {
	t.Helper()
	b, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if content, ok := got["content"].(string); !ok || content != output {
		t.Errorf("want content string %q, got %s", output, b)
	}
	if got["role"] != "tool" || got["tool_call_id"] != id {
		t.Errorf("want tool response for %q, got %s", id, b)
	}
}

func TestSubAgentAndExploreToolHistory(t *testing.T) {
	tc := ToolCall{ID: "abc", Type: "function", Function: ToolCallFunc{Name: "Read"}}
	history := []ChatMessage{
		{Role: "assistant", ToolCalls: []ToolCall{tc}},
		toolResultMessage(tc, ""),
	}
	got := sanitizeToolPairs(history)
	if len(got) != 2 || len(got[0].ToolCalls) != 1 || got[1].Name != "Read" {
		t.Fatalf("lost tool pair: %+v", got)
	}
	assertToolResultJSON(t, got[1], tc.ID, "")
}
