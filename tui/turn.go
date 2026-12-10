package tui

import (
	"context"
	"errors"

	"axoncode/agent"
	"axoncode/runner"
	"axoncode/workflow"

	tea "charm.land/bubbletea/v2"
)

type turnEventMsg struct {
	turn  *runner.Turn
	event runner.Event
}

func listenToTurn(turn *runner.Turn) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-turn.Events()
		if !ok {
			return nil
		}
		return turnEventMsg{turn: turn, event: event}
	}
}

func (m model) updateTurn(msg turnEventMsg) (tea.Model, tea.Cmd) {
	if msg.turn != m.turn {
		return m, nil
	}
	event := msg.event
	switch ev := event.Message.(type) {
	case agent.ToolCallStartMsg:
		if event.Resolved {
			m.reviewPending = false
			m.reviewRequestID = 0
			m.refreshViewport()
			return m, listenToTurn(m.turn)
		}
		m.reviewRequestID = event.RequestID
	case agent.AskUserMsg:
		if event.Resolved {
			m.askPending = false
			m.askRequestID = 0
			m.refreshViewport()
			return m, listenToTurn(m.turn)
		}
		m.askRequestID = event.RequestID
	case agent.StreamErrMsg:
		if errors.Is(ev.Err, context.Canceled) {
			return m.finishInterrupted(), nil
		}
		return m.Update(ev)
	case agent.StreamDoneMsg:
		return m.Update(ev)
	case agent.PrefixSnapshotMsg:
		return m, listenToTurn(m.turn)
	}
	next, cmd := m.Update(event.Message)
	return next, tea.Batch(cmd, listenToTurn(msg.turn))
}

func (m *model) turnRequest(text string) runner.Request {
	if m.runner == nil {
		m.runner = runner.New(runner.Options{Interactive: true})
	}
	models := m.models
	models.Flash.Vision = m.visionByModel[modelCapKey(models.Flash)]
	models.Pro.Vision = m.visionByModel[modelCapKey(models.Pro)]
	req := runner.Request{
		Models: models, History: m.history, Mode: m.mode, Workspace: m.workspace,
		SkillCatalog: m.skillCatalog, Summary: m.summary, ForceRole: m.modelPin,
		WorkingMode: m.workingMode, Session: m.session, UserText: text,
	}
	if req.Session != nil {
		req.PrefixSignature = m.prefixSignature()
	}
	return req
}

func (m *model) startChatTurn(text string) tea.Cmd {
	req := m.turnRequest(text)
	turn, err := m.runner.StartChat(context.Background(), req)
	return m.attachTurn(turn, err)
}

func (m *model) runWorkflow(text string, script *workflow.Script, args any) tea.Cmd {
	req := m.turnRequest(text)
	turn, err := m.runner.StartWorkflow(context.Background(), req, script, args)
	return m.attachTurn(turn, err)
}

func (m *model) attachTurn(turn *runner.Turn, err error) tea.Cmd {
	if err != nil {
		m.streaming = false
		m.thinking = false
		m.status = "error"
		m.appendChat("System", err.Error())
		return nil
	}
	m.turn = turn
	return listenToTurn(turn)
}
