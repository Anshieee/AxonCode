package skill

import (
	"fmt"
	"strings"
)

// Catalog 把所有可用 skill 拼成给 LLM 看的简短目录。
// 格式:每行 "- <name>: <description>"。空 loader / 空目录返回空串。
//
// 刻意不带 scope:曾用 "- <name> (<scope>): <desc>",模型(尤其小模型)会把 " (builtin)" 这类
// scope 括号连同 name 一起抄进 LoadSkill,导致精确匹配失败、加载报错(issue #201 附带发现的
// karpathy-guidelines 加载失败)。scope(builtin/global/workspace)对模型选 skill 没有决策价值
// —— 它只按 description 匹配任务 —— 去掉最省事也最不易出错。scope 仍保留在给**人**看的
// /skills 列表里(那里不会被模型抄)。
func Catalog(l *Loader) string {
	if l == nil {
		return ""
	}
	metas := l.List()
	if len(metas) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, m := range metas {
		desc := m.Description
		if desc == "" {
			desc = "(无 description)"
		}
		fmt.Fprintf(&sb, "- %s: %s\n", m.Name, desc)
	}
	return sb.String()
}
