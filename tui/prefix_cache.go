package tui

import "axoncode/agent"

// compactCtxWin 返回压缩基准窗口 —— 所有"上下文占了多少"的判断都必须用它,包括:
// 压缩触发线、影子压缩档位、以及右栏那个百分比的分母。
//
// 取 Pro 的窗口:压缩阈值是整个会话的全局属性,而 flash/pro 会在会话里来回切,
// 按"当前活跃模型"取会让同一段历史在不同轮显示出不同的占用率。曾经右栏就是这么取的,
// 结果 pro=512K / flash=128K 的配置下,压缩把上下文砍到 17% 后右栏仍显示 71%(issue #232)。
// Pro 未配置时退 65536 —— 与既有各处的兜底值保持一致。
func (m *model) compactCtxWin() int {
	if w := m.models.Pro.ContextWindow; w > 0 {
		return w
	}
	return 65536
}

// lastPromptTokens 返回"下一次请求 prompt 大约多大"的 token 数,用于压缩触发判断。
// 优先用 API 上次返回的真实 prompt_tokens(精确);若没有(后端没返回 usage)则退回本地估算。
func (m *model) lastPromptTokens() int {
	if m.lastUsage != nil && m.lastUsage.PromptTokens > 0 {
		return m.lastUsage.PromptTokens
	}
	return m.estimatePromptTokens()
}

// estimateHistoryTokens / estimatePromptTokens 是 agent 包压缩估算的薄封装,填入本 model 的字段。
// token 估算与 tiktoken 分词器都已下沉到 agent/compact.go。
func (m *model) estimateHistoryTokens() int {
	return agent.EstimateHistoryTokens(m.history)
}

func (m *model) estimatePromptTokens() int {
	return agent.EstimatePromptTokens(m.workspace, m.skillCatalog, m.summary, m.history)
}
