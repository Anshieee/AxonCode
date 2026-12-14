package app

import (
	"context"
	"os"

	"axoncode/agent"
	"axoncode/runner"
)

func Execute(ctx context.Context, cfg agent.ModelConfig, prompt string, write func(string)) error {
	wd, _ := os.Getwd()
	home, _ := os.UserHomeDir()

	_, skillCatalog := prepareTools(wd, home, cfg)
	svc := New(runner.Request{Models: cfg, Mode: agent.AgentMode_Auto, Workspace: wd, SkillCatalog: skillCatalog}, false, false)
	defer svc.Close()
	sub := svc.Subscribe()
	defer sub.Close()
	if _, err := svc.Send(ctx, Input{Text: prompt}); err != nil {
		return err
	}
	for {
		u, ok := sub.Next()
		if !ok {
			return context.Canceled
		}
		switch msg := u.Event.Message.(type) {
		case agent.TokenMsg:
			write(string(msg))
		case agent.StreamErrMsg:
			return msg.Err
		case agent.StreamDoneMsg:
			return nil
		}
	}
}
