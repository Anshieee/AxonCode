package agent

import "strings"

// 历史中的空 user 消息可能来自残缺的会话记录。恢复时保留消息位置并说明内容丢失。
const lostUserContent = "(此前这条消息的内容已丢失)"

// HistoryRepair 记录一次修复都动了什么,供 UI 如实告知用户。
type HistoryRepair struct {
	Filled  int // 补了内容的消息数
	Dropped int // 丢弃的消息数
}

func (r HistoryRepair) Any() bool { return r.Filled > 0 || r.Dropped > 0 }

// RepairHistory 检查并修复从磁盘恢复的历史,返回修好的副本与改动统计。
//
// 逐类处理:
//
//	system 空          → 丢弃。system prompt 每轮由 BuildSystemPrompt 现建,存下来的空壳纯属垃圾。
//	user 空            → 填占位,**不丢弃**。丢掉可能让历史以 assistant 开头,那是另一种 400;
//	                     填占位则结构不变,模型还能看出这里出过问题。
//	user 空 + 有图      → 原样保留。图片渲染那一层会把内容补上(见 image_render.go)。
//	tool 空            → 工具可以没有输出,原样保留与调用的配对。
//	assistant 空        → 不动。带 tool_calls 时省略 content 是 OpenAI 的标准形状;
//	                     不带时序列化会补空串,两种都不会触发 400。
//
// 入参不被修改;没有任何需要修的地方时直接返回原切片,不做无谓拷贝。
func RepairHistory(msgs []ChatMessage) ([]ChatMessage, HistoryRepair) {
	var r HistoryRepair
	need := false
	for _, m := range msgs {
		if repairKind(m) != repairNone {
			need = true
			break
		}
	}
	if !need {
		return msgs, r
	}

	out := make([]ChatMessage, 0, len(msgs))
	for _, m := range msgs {
		switch repairKind(m) {
		case repairDrop:
			r.Dropped++
		case repairFillUser:
			m.Content = lostUserContent
			r.Filled++
			out = append(out, m)
		default:
			out = append(out, m)
		}
	}
	return out, r
}

type repairAction int

const (
	repairNone repairAction = iota
	repairDrop
	repairFillUser
)

func repairKind(m ChatMessage) repairAction {
	// ContentParts 自带内容,序列化走数组分支,不会丢 content。
	if len(m.ContentParts) > 0 || strings.TrimSpace(m.Content) != "" {
		return repairNone
	}
	switch m.Role {
	case "system":
		return repairDrop
	case "user":
		if len(m.ImagePaths) > 0 {
			return repairNone // 图片渲染层会补内容
		}
		return repairFillUser
	}
	return repairNone
}
