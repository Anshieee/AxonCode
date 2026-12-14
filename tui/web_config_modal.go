package tui

import (
	"axoncode/app"
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

// openWebConfigModal 给 /web-config:弹单行输入框设置 web 面板绑定 IP + 端口。
// 预填当前 meta.json 里的值,方便在原值上改。
func (m *model) openWebConfigModal() {
	m.showWebConfig = true
	m.webConfigErr = ""
	cur := metaGet()
	val := strings.TrimSpace(cur.WebHost)
	if cur.WebPort > 0 {
		if val == "" {
			val = "127.0.0.1"
		}
		val += " " + strconv.Itoa(cur.WebPort)
	}
	m.webConfigInput.SetValue(val)
	m.webConfigInput.Focus()
	m.input.Blur()
}

// submitWebConfig 解析 "<IP> [端口]",校验后写入 meta.json,并热重绑 web 服务、立刻显示新地址。
// 成功关弹窗;失败留 webConfigErr 重试。
func (m *model) submitWebConfig() {
	url, host, port, err := m.runtime.ConfigureDashboard(m.webConfigInput.Value())
	switch err {
	case nil:
	case app.ErrHost:
		m.webConfigErr = T("web.config.err.host")
		return
	case app.ErrPort:
		m.webConfigErr = T("web.config.err.port")
		return
	default:
		m.webConfigErr = fmt.Sprintf(T("web.config.relisten_failed"), err.Error())
		return
	}
	m.showWebConfig = false
	m.webConfigErr = ""
	m.webConfigInput.Blur()
	m.input.Focus()

	shownHost := host
	if shownHost == "" {
		shownHost = "127.0.0.1"
	}
	portText := T("web.config.port.random")
	if port > 0 {
		portText = strconv.Itoa(port)
	}
	m.appendChat("System", fmt.Sprintf(T("web.config.saved"), shownHost, portText))

	if url != "" {
		m.webURL = url
		m.appendChat("System", fmt.Sprintf(T("web.ready"), url))
		if webURLExposed(url) {
			m.appendChat("System", T("web.ready.lan"))
		}
	}
}

// webConfigModalBlock 渲染 /web-config 弹窗。
func (m model) webConfigModalBlock() string {
	title := lipgloss.NewStyle().Bold(true).Foreground(strongFgColor).Render(T("web.config.title"))
	hint := lipgloss.NewStyle().Foreground(dimColor).Render(T("web.config.hint"))
	inputBlock := lipgloss.NewStyle().Foreground(dimColor).Render("IP / Port:") + "\n  " + m.webConfigInput.View()

	parts := []string{title, "", hint, "", inputBlock}
	if m.webConfigErr != "" {
		parts = append(parts, "", lipgloss.NewStyle().Foreground(errColor).Render("✗ "+m.webConfigErr))
	}
	parts = append(parts, "", lipgloss.NewStyle().Foreground(dimColor).Render(T("web.config.footer")))
	content := lipgloss.JoinVertical(lipgloss.Left, parts...)

	return wrapModal(content, 64, m.width)
}
