package agent

import (
	"context"
	"testing"
)

func TestLSPInstallPrompt(t *testing.T) {
	for _, tc := range []struct {
		answer string
		want   bool
	}{
		{"", false}, {"install", false},
		{`{"answers":[{"selected":["skip"]}]}`, false},
		{`{"answers":[{"selected":["skip","install"]}]}`, false},
		{`{"answers":[{"selected":["install"]}]}`, true},
	} {
		events := make(chan Event, 1)
		result := make(chan bool, 1)
		go func() { result <- installPrompt(events)(t.Context(), "source and destination") }()
		msg := (<-events).(AskUserMsg)
		if len(msg.Questions) != 1 || msg.Questions[0].Options[0].Value != "skip" {
			t.Fatal(msg)
		}
		msg.ResponseCh <- tc.answer
		if got := <-result; got != tc.want {
			t.Errorf("%q: %v", tc.answer, got)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if installPrompt(make(chan Event))(ctx, "") {
		t.Fatal("canceled prompt approved")
	}
}
