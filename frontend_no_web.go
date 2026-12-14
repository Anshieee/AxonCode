//go:build no_web

package main

import (
	"errors"

	"axoncode/app"
)

func startWeb(*app.Workspace) (dashboard, string, error) {
	return nil, "", errors.New("web disabled in this build")
}
