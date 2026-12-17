package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"axoncode/app"
	"axoncode/tools"
)

func RunLSP(ctx context.Context, in io.Reader, out io.Writer) error {
	mode := tools.SandboxMode(app.Settings().Sandbox)
	if mode == tools.SandboxDocker || mode == tools.SandboxOff {
		defer tools.SetSandboxMode(tools.CurrentSandboxMode())
		tools.SetSandboxMode(mode)
	}
	scanner := bufio.NewScanner(in)
	p := app.NewLSPMenu()
	for {
		fmt.Fprintln(out, "\n"+p.Title)
		if p.Detail != "" {
			fmt.Fprintln(out, p.Detail)
		}
		for i, row := range p.Rows {
			fmt.Fprintf(out, "%2d  %s\n", i+1, row)
		}
		fmt.Fprint(out, "编号 · 0 返回 · q 退出 > ")
		if !scanner.Scan() {
			return scanner.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "q" {
			return nil
		}
		n, err := strconv.Atoi(line)
		if err != nil || n < 0 || n > len(p.Rows) {
			continue
		}
		if n == 0 {
			if p.Back() {
				return nil
			}
			continue
		}
		p.Index = n - 1
		if run := p.Enter(); run != nil {
			work, cancel := signal.NotifyContext(ctx, os.Interrupt)
			fmt.Fprintln(out, run(work))
			cancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			p = app.NewLSPMenu()
		}
	}
}
