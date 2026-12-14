package app

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

var ErrHost = errors.New("invalid dashboard host")
var ErrPort = errors.New("invalid dashboard port")

// ConfigureDashboard commits the new address only after the replacement
// listener is available. A disabled dashboard simply saves the preference.
func (w *Workspace) ConfigureDashboard(value string) (string, string, int, error) {
	fields := strings.Fields(value)
	host, port := "", 0
	if len(fields) > 0 {
		host = fields[0]
	}
	if host != "" && host != "localhost" && net.ParseIP(host) == nil {
		return "", "", 0, ErrHost
	}
	if len(fields) > 1 {
		p, err := strconv.Atoi(fields[1])
		if len(fields) > 2 || err != nil || p < 0 || p > 65535 {
			return "", "", 0, ErrPort
		}
		port = p
	}
	var url string
	if w.Relisten != nil {
		var err error
		url, err = w.Relisten(host, port)
		if err != nil {
			return "", "", 0, err
		}
	}
	UpdateSettings(func(m *Preferences) { m.WebHost = host; m.WebPort = port })
	return url, host, port, nil
}
