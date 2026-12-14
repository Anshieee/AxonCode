//go:build !no_web

package main

import (
	"axoncode/app"
	"axoncode/web"
)

type webDashboard struct {
	*web.Server
	detach func()
	done   chan error
}

func (d *webDashboard) Close()             { d.detach(); d.Server.Close() }
func (d *webDashboard) Done() <-chan error { return d.done }

func startWeb(w *app.Workspace) (dashboard, string, error) {
	lang := app.Settings().Lang
	if lang == "" {
		lang = "zh"
	}
	h := web.NewHub(w.Models.Flash.Model, w.Models.Pro.Model, w.Root, lang)
	srv := web.NewServer(h)
	srv.SetToken(w.Session.WebToken())
	url, err := srv.Listen(app.WebHost(), app.WebPort())
	if err != nil {
		return nil, "", err
	}
	d := &webDashboard{Server: srv, detach: srv.Bind(w), done: make(chan error, 1)}
	go func() { d.done <- srv.Serve() }()
	return d, url, nil
}
