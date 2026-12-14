package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

func (w *Workspace) Submit(ctx context.Context, text string) error {
	fields := strings.Fields(text)
	if len(fields) > 0 {
		fields[0] = strings.ToLower(fields[0])
	}
	in := Input{Text: text}
	if len(fields) > 0 && strings.HasPrefix(fields[0], "/") {
		switch fields[0] {
		case "/goal":
			var err error
			in, err = ParseGoal(text)
			if err != nil {
				return err
			}
		case "/resume":
			return w.Resume(ctx)
		case "/agents":
			w.reportTask()
			return nil
		case "/cancel-agent":
			if len(fields) != 2 {
				return fmt.Errorf("用法 /cancel-agent ID")
			}
			id, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				return err
			}
			return w.CancelChild(id)
		case "/new":
			return w.NewSession()
		case "/compact":
			return w.Compact()
		case "/undo":
			_, err := w.Undo()
			return err
		case "/plan", "/review", "/auto":
			return w.SetControl("mode", fields[0][1:])
		case "/model", "/sandbox", "/working-mode", "/lang":
			if len(fields) != 2 {
				return fmt.Errorf("expected a value for %s", fields[0])
			}
			return w.SetControl(map[string]string{"/model": "routing", "/sandbox": "sandbox", "/working-mode": "working_mode", "/lang": "lang"}[fields[0]], fields[1])
		case "/session-rename":
			if len(fields) < 2 {
				return fmt.Errorf("missing session name")
			}
			return w.Rename("", strings.Join(fields[1:], " "))
		case "/workflow", "/ultracode":
			var err error
			in, err = w.WorkflowInput(text)
			if err != nil {
				return err
			}
		case "/config", "/provider", "/web-config", "/sessions", "/session-delete", "/reasoning", "/exit":
			return fmt.Errorf("%s 需要通过界面操作", fields[0])
		}
	}
	_, err := w.Send(ctx, in)
	return err
}

func (w *Workspace) WorkflowInput(text string) (Input, error) {
	fields := strings.Fields(text)
	in := Input{Text: text}
	if len(fields) < 2 {
		return Input{}, fmt.Errorf("missing workflow name or description")
	}
	if strings.EqualFold(fields[0], "/ultracode") {
		desc := strings.Join(fields[1:], " ")
		in.Text = "使用 `creating-workflows` 技能,为下面的需求创建一个 workflow:取一个合适的 kebab-case 名字," +
			"调用 Workflow 工具(action=create)保存。创建完成后,用一句话告诉我 workflow 名字以及用 `/workflow <名字>` 运行。\n\n需求:" + desc

		return in, nil
	}

	script, err := w.Workflows.Load(fields[1])
	if err != nil {
		return Input{}, err
	}
	in.Workflow = script
	in.Args = parseWorkflowArgs(fields[2:])
	return in, nil
}

func parseWorkflowArgs(toks []string) any {
	if len(toks) == 0 {
		return nil
	}
	if len(toks) == 1 && !strings.Contains(toks[0], "=") {
		return toks[0]
	}
	out := map[string]string{}
	for _, t := range toks {
		if i := strings.IndexByte(t, '='); i > 0 {
			out[t[:i]] = t[i+1:]
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
