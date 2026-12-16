package agent

import (
	"context"
	"encoding/json"
)

type interactiveKey struct{}

// WithInteractivePrompts enables optional tool prompts only for frontends
// that have a user answering requests.
func WithInteractivePrompts(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

func installPrompt(ch chan<- Event) func(context.Context, string) bool {
	return func(ctx context.Context, prompt string) bool {
		reply := make(chan string, 1)
		q := AskQuestion{Question: prompt, Options: []AskOption{{Label: "跳过", Value: "skip"}, {Label: "安装", Value: "install"}}}
		select {
		case <-ctx.Done():
			return false
		case ch <- AskUserMsg{Questions: []AskQuestion{q}, ResponseCh: reply}:
		}
		select {
		case <-ctx.Done():
			return false
		case answer := <-reply:
			var response struct{ Answers []struct{ Selected []string } }
			return json.Unmarshal([]byte(answer), &response) == nil && len(response.Answers) == 1 && len(response.Answers[0].Selected) == 1 && response.Answers[0].Selected[0] == "install"
		}
	}
}
