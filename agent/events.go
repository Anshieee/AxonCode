package agent

// Event is an ordered update from a chat turn or workflow run.
// The receiver can project events into a terminal, browser, or CLI output.
type Event interface {
	agentEvent()
}

func (TokenMsg) agentEvent()             {}
func (ReasoningTokenMsg) agentEvent()    {}
func (StreamErrMsg) agentEvent()         {}
func (StreamDoneMsg) agentEvent()        {}
func (RetryNoticeMsg) agentEvent()       {}
func (ToolCallStartMsg) agentEvent()     {}
func (ToolCallResultMsg) agentEvent()    {}
func (ModelSwitchMsg) agentEvent()       {}
func (HistoryUpdateMsg) agentEvent()     {}
func (CompactedMsg) agentEvent()         {}
func (CompactingMsg) agentEvent()        {}
func (CompactFailedMsg) agentEvent()     {}
func (OutputBudgetLowMsg) agentEvent()   {}
func (ContextReclaimedMsg) agentEvent()  {}
func (VisionUnsupportedMsg) agentEvent() {}
func (PrefixSnapshotMsg) agentEvent()    {}
func (UsageMsg) agentEvent()             {}
func (AskUserMsg) agentEvent()           {}
func (PlanCreatedMsg) agentEvent()       {}
func (TaskStatusMsg) agentEvent()        {}
