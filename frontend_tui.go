//go:build !no_tui

package main

import (
	"axoncode/app"
	"axoncode/tui"
)

func terminal(w *app.Workspace, setup bool, url string) error {
	return tui.Run(w, setup, version, url)
}
