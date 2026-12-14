package app

import (
	"context"
	"os"
	"strings"

	"axoncode/agent"
	"axoncode/runner"
	"axoncode/tools"
)

func Execute(ctx context.Context, cfg agent.ModelConfig, prompt string, write func(string)) error {
	wd, _ := os.Getwd()
	home, _ := os.UserHomeDir()

	_, skillCatalog := prepareTools(wd, home, cfg)
	defer tools.CloseLSP()
	svc := New(runner.Request{Models: cfg, Mode: agent.AgentMode_Auto, Workspace: wd, SkillCatalog: skillCatalog}, false, false)
	defer svc.Close()
	sub := svc.Subscribe()
	defer sub.Close()
	in := Input{Text: prompt}
	if strings.HasPrefix(prompt, "/goal ") {
		var err error
		in, err = ParseGoal(prompt)
		if err != nil {
			return err
		}
	}
	var buf strings.Builder
	if _, err := svc.Send(ctx, in); err != nil {
		return err
	}
	for {
		u, ok := sub.Next()
		if !ok {
			return context.Canceled
		}
		switch msg := u.Event.Message.(type) {
		case agent.TokenMsg:
			if in.Required != "" {
				buf.WriteString(string(msg))
			} else {
				write(string(msg))
			}
		case agent.StreamErrMsg:
			if u.Retrying {
				buf.Reset()
				continue
			}
			return msg.Err
		case agent.StreamDoneMsg:
			if buf.Len() > 0 {
				write(buf.String())
			}
			return nil
		}
	}
}
