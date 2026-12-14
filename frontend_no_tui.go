//go:build no_tui

package main

import (
	"errors"

	"axoncode/app"
)

func upgrade() error { return errors.New("upgrade disabled in this build") }
func terminal(*app.Workspace, bool, dashboard, string) error {
	return errors.New("terminal disabled in this build; use web or exec")
}
