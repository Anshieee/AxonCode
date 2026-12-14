//go:build !no_tui

package main

import (
	"axoncode/app"
	"axoncode/tui"
)

func upgrade() error { return tui.RunUpgrade() }
func terminal(w *app.Workspace, setup bool, srv dashboard, url string) error {
	return tui.Run(w, setup, version, srv, url)
}
