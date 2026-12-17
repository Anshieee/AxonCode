package app

import (
	"context"
	"strings"

	"axoncode/internal/lsp"
	"axoncode/tools"
)

// LSPMenu keeps the exact actions previewed by the user until confirmation.
type LSPMenu struct {
	Title, Detail string
	Rows          []string
	Index         int
	services      []lsp.Service
	selected      int
	choices       [][]lsp.Action
	pending       []lsp.Action
}

func NewLSPMenu() *LSPMenu {
	p := &LSPMenu{Title: "LSP · 语言服务器", services: lsp.Services(), selected: -1}
	var updates, clean []lsp.Action
	for _, s := range p.services {
		p.Rows = append(p.Rows, s.Name+"   "+s.Status)
		for _, a := range s.Actions {
			switch a.Operation() {
			case "update":
				updates = append(updates, a)
			case "clean":
				clean = append(clean, a)
			}
		}
	}
	if len(updates) > 0 {
		p.Rows = append(p.Rows, "升级全部可更新服务")
		p.choices = append(p.choices, updates)
	}
	if len(clean) > 0 {
		p.Rows = append(p.Rows, "清理全部缓存")
		p.choices = append(p.choices, clean)
	}
	return p
}

func (p *LSPMenu) Back() bool {
	if p.pending != nil {
		if p.selected >= 0 {
			p.open(p.selected)
		} else {
			*p = *NewLSPMenu()
		}
		return false
	}
	if p.selected < 0 {
		return true
	}
	i := p.selected
	*p = *NewLSPMenu()
	p.Index = i
	return false
}

func (p *LSPMenu) open(i int) {
	s := p.services[i]
	p.selected = i
	p.Title = s.Name + " · " + s.Status
	p.Detail = s.Details
	p.Rows = nil
	p.choices = nil
	p.pending = nil
	p.Index = 0
	for _, a := range s.Actions {
		p.Rows = append(p.Rows, a.Label)
		p.choices = append(p.choices, []lsp.Action{a})
	}
	p.Rows = append(p.Rows, "返回")
}

// Enter returns work only after a separate, default-cancel confirmation.
func (p *LSPMenu) Enter() func(context.Context) string {
	i := p.Index
	if p.pending != nil {
		if i == 0 {
			p.Back()
			return nil
		}
		actions := p.pending
		mode := tools.CurrentSandboxMode()
		return func(ctx context.Context) string {
			var results []string
			for _, a := range actions {
				if ctx.Err() != nil {
					results = append(results, "已取消")
					break
				}
				msg, err := tools.ManageLSP(ctx, mode, a)
				if err != nil {
					msg = err.Error()
				}
				results = append(results, a.Server()+" · "+msg)
			}
			return strings.Join(results, "\n")
		}
	}
	if p.selected < 0 {
		if i < len(p.services) {
			p.open(i)
			return nil
		}
		i -= len(p.services)
	} else if i == len(p.choices) {
		p.Back()
		return nil
	}
	p.pending = p.choices[i]
	var lines []string
	for _, a := range p.pending {
		lines = append(lines, a.Preview)
	}
	p.Title = "LSP · 确认操作"
	p.Detail = strings.Join(lines, "\n")
	p.Rows = []string{"取消", "确认执行"}
	p.Index = 0
	return nil
}
