//go:build no_tui

package main

import (
	"errors"

	"axoncode/app"
)

func terminal(*app.Workspace, bool, string) error {
	return errors.New("terminal disabled in this build; use web or exec")
}
