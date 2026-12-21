package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"axoncode/tools"
)

type toolScope uint8

const (
	directToolScope toolScope = iota
	mainToolScope
	childToolScope
	exploreToolScope
)

type toolPolicy struct {
	mode  AgentMode
	scope toolScope
	emit  func(Event)
}

// Resolve once, before dispatch (including agent-handled calls). Keep the
// selected executor and effective arguments stable across the review wait.
type authorizedCall struct {
	ctx  context.Context
	tool tools.Tool
	args map[string]any
}

func (p toolPolicy) authorize(ctx context.Context, tc ToolCall, lastFile *string) (*authorizedCall, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name := tc.Function.Name
	// The main stream pairs every result with a start, even on parse or policy
	// failure. Child streams only surface requests requiring an answer.
	start := ToolCallStartMsg{Name: name, Args: tc.Function.Arguments}
	defer func() {
		if p.scope == mainToolScope && start.ReviewCh == nil && ctx.Err() == nil {
			p.emit(start)
		}
	}()
	t := tools.Find(name)
	if t == nil {
		return nil, fmt.Errorf("未注册的工具: %s", name)
	}
	if p.scope == exploreToolScope && (!exploreToolNames[name] || p.mode != AgentMode_Plan) {
		return nil, fmt.Errorf("Explore 禁止调用 %s", name)
	}
	// Child agents have no dispatcher for main-loop tools. Reject them
	// before asking for approval, even if the model saw their schemas.
	if p.scope == childToolScope && (name == "CreatePlan" || (t.Executor == nil && t.ExecuteContext == nil)) {
		return nil, fmt.Errorf("子任务不能调用 %s", name)
	}
	args, err := tools.ParseArgs(tc.Function.Arguments)
	if err != nil || args == nil {
		return nil, fmt.Errorf("参数解析失败: %s 需要 JSON 对象", name)
	}
	// Update alone can infer a missing path (#81). Display and pin the
	// same target that will reach the executor.
	if name == "Update" && lastFile != nil && *lastFile != "" {
		if path, _ := args["path"].(string); strings.TrimSpace(path) == "" {
			args["path"] = *lastFile
			raw, err := json.Marshal(args)
			if err != nil {
				return nil, err
			}
			start.Args = string(raw)
		}
	}
	call := &authorizedCall{ctx: ctx, tool: *t, args: args}
	effect, err := call.tool.Effect(args)
	if err != nil {
		return nil, fmt.Errorf("工具 %s 参数错误: %w", name, err)
	}
	switch effect {
	case tools.Query, tools.Modify, tools.AlwaysConfirm:
	default:
		return nil, fmt.Errorf("工具 %s 操作未知，拒绝执行", name)
	}
	switch p.mode {
	case AgentMode_Plan:
		if effect != tools.Query {
			return nil, fmt.Errorf("当前是 plan 模式，禁止 %s 的非只读操作", name)
		}
		call.ctx = tools.WithoutLSPInstall(ctx)
		// A batch preview normally refreshes the baseline for a later edit.
		// In Plan only an explicit Read may establish or refresh that baseline.
		if name == "Update" {
			call.ctx = tools.WithFileVersions(call.ctx, new(tools.FileVersions))
		}
	case AgentMode_Auto, AgentMode_Review:
	default:
		return nil, fmt.Errorf("未知模式 %q，拒绝执行 %s", p.mode, name)
	}
	review := effect == tools.AlwaysConfirm || (effect == tools.Modify && p.mode == AgentMode_Review)
	if review {
		if p.emit == nil {
			return nil, fmt.Errorf("%s 需要用户审核", name)
		}
		call.ctx, err = prepareFileReview(ctx, name, args)
		if err != nil {
			return nil, err
		}
		reply := make(chan bool, 1)
		start.ReviewCh = reply
		if p.scope == childToolScope {
			start.ReviewDone = ctx.Done()
		}
		p.emit(start)
		select {
		case approved := <-reply:
			if !approved {
				return nil, fmt.Errorf("操作已被用户拒绝")
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return call, nil
}

func (p toolPolicy) execute(ctx context.Context, tc ToolCall, lastFile *string, diagnose func(context.Context, string) string) tools.ToolResult {
	call, err := p.authorize(ctx, tc, lastFile)
	if err != nil {
		return tools.ToolResult{Output: err.Error()}
	}
	return call.run(lastFile, diagnose)
}
