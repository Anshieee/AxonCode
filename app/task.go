package app

import "axoncode/agent"

// Task records the user's goal and the plan reported by agent/workflow events.
// A completed turn does not imply external acceptance of its result.
type Task struct {
	Mode     agent.AgentMode
	Required string
	Attempt  int
	Verdict  string
	Workflow bool
	Children []Child
	Goal     string
	Status   string
	Plan     []agent.PlanItem
	Phases   []string
	PlanKind string
}

func (s *Service) saveTask() {
	if mgr := s.cfg.Session; mgr != nil && !s.state.Pending {
		if err := mgr.SaveGob("task.gob", s.state.Task); err != nil {
			s.notice(err.Error())
		}
	}
}

func (s *Service) readTask() Task {
	var task Task
	if s.cfg.Session.LoadGob("task.gob", &task) != nil {
		return Task{}
	}
	if task.Status == "running" {
		task.Status = "interrupted"
	}
	if task.Status == "interrupted" || task.Status == "failed" {
		for i, p := range task.Plan {
			if p.Status == agent.PlanStatusRunning || p.Status == agent.PlanStatusPending {
				task.Plan[i].Status = agent.PlanStatusBlocked
			}
		}
	}
	task.stopChildren()
	return task
}
