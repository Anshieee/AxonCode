package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"axoncode/agent"
	"axoncode/app"
)

func RunExec(cfg agent.ModelConfig, prompt string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	err := app.Execute(ctx, cfg, prompt, func(text string) { fmt.Print(text) })
	fmt.Println()
	return err
}
