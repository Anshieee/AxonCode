package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"axoncode/agent"
	"axoncode/runner"
)

// ParseGoal uses a literal, case-sensitive acceptance check. No shell or
// model-generated verifier is executed.
func ParseGoal(text string) (Input, error) {
	_, rest, ok := strings.Cut(strings.TrimSpace(text), " ")
	rest = strings.TrimSpace(rest)
	retry := strings.HasPrefix(rest, "--retry ")
	if retry {
		rest = strings.TrimSpace(strings.TrimPrefix(rest, "--retry "))
	}
	required, goal, sep := strings.Cut(rest, "|")
	goal, required = strings.TrimSpace(goal), strings.TrimSpace(required)
	if !ok || !sep || goal == "" || required == "" {
		return Input{}, errors.New("用法 /goal [--retry] 验收文本 | 任务")
	}
	return Input{Text: goal, Required: required, Retry: retry}, nil
}

func (s *Service) evaluate() error {
	st := &s.state
	for _, p := range st.Plan {
		if p.Status != agent.PlanStatusDone {
			return fmt.Errorf("计划节点 %s 尚未成功 (%s)", p.ID, p.Status)
		}
	}
	if st.Required == "" {
		return nil
	}
	h := st.History
	if len(h) == 0 || h[len(h)-1].Role != "assistant" || !strings.Contains(h[len(h)-1].Content, st.Required) {
		return errors.New("验收未通过，最终回复缺少指定文本")
	}
	return nil
}

// Finish and schedule a possible retry under one lock, before queued user input.
func (s *Service) finishTask(u *Update, done, canceled bool) {
	st := &s.state
	s.waiting = nil
	st.Turn = nil
	for id, cancel := range s.children {
		cancel()
		delete(s.children, id)
	}
	st.stopChildren()
	st.Status = "done"
	if canceled {
		st.Status = "interrupted"
	} else if !done {
		st.Status = "failed"
	} else if err := s.evaluate(); err != nil {
		st.Status = "failed"
		st.Verdict = err.Error()
		u.Event.Message = agent.StreamErrMsg{Err: err}
	} else if st.Required != "" {
		st.Verdict = "验收通过"
		s.notice(st.Verdict)
	}
	s.saveTask()
	canRetry := s.current.Retry && !s.usedTool && st.Required != "" && s.current.Workflow == nil
	if done && st.Status == "failed" && canRetry && !s.closed && s.turnCtx.Err() == nil {
		prev := st.Task
		in := Input{Text: fmt.Sprintf("继续完成原任务 %s。最终回复必须包含 %q。", prev.Goal, prev.Required), continuation: &prev}
		s.queue = append([]queuedInput{{ctx: s.turnCtx, input: in}}, s.queue...)
		u.Retrying = true
		s.notice("本次未完成，自动重试一次")
	}
	s.current = Input{}
	s.turnCtx = nil
}

func (w *Workspace) Resume(ctx context.Context) error {
	s := w.Service
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.busy() {
		return runner.ErrBusy
	}
	prev := s.state.Task
	if s.state.Pending && s.cfg.Session != nil {
		prev = s.readTask()
	}
	if prev.Goal == "" || (prev.Status != "interrupted" && prev.Status != "failed") {
		return errors.New("没有可续跑的任务")
	}
	in := Input{Text: "根据当前历史继续以下任务，先检查已有进度，避免重复已完成的操作。\n" + prev.Goal}
	if prev.Workflow {
		if w.Workflows == nil {
			return errors.New("工作流不可用")
		}
		var err error
		in, err = w.WorkflowInput(prev.Goal)
		if err != nil {
			return err
		}
	}
	in.continuation = &prev
	if prev.Required != "" {
		in.Text += fmt.Sprintf("\n最终回复必须包含 %q。", prev.Required)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.state.Pending {
		s.load()
	}
	// Never resume a restricted task with a more permissive default after restart.
	if prev.Mode == agent.AgentMode_Plan || prev.Mode == agent.AgentMode_Review && s.state.Mode == agent.AgentMode_Auto {
		s.state.Mode = prev.Mode
		s.emit(Update{Kind: "mode", Text: string(prev.Mode), State: s.snapshot()})
	}
	return s.start(ctx, in)
}
