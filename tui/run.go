package tui

import (
	"os"

	"axoncode/app"

	tea "charm.land/bubbletea/v2"
)

type listener interface {
	Relisten(string, int) (string, error)
}

func Run(w *app.Workspace, needsSetup bool, version string, srv listener, url string) error {
	os.Stderr.Write([]byte("\x1b[3J"))
	m := initialModel(w.Models, needsSetup, version, w, srv, url)
	sub := w.Subscribe()
	defer sub.Close()
	m.updates = sub
	_, err := tea.NewProgram(m).Run()
	return err
}
