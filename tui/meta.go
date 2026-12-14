package tui

import "axoncode/app"

type meta = app.Preferences
type modelCaps = app.ModelCaps

var (
	metaGet         = app.Settings
	metaUpdate      = app.UpdateSettings
	webEnabled      = app.WebEnabled
	webHost         = app.WebHost
	webPort         = app.WebPort
	modelPinDefault = app.ModelPinDefault
)
