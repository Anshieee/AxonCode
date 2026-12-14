package app

import (
	"errors"

	"axoncode/agent"
	"axoncode/config"
	"axoncode/runner"
	"axoncode/tools"
)

// SaveModels applies the same defaults and capability cache as startup.
// The previous provider archive survives a failed save of the new one.
func (s *Service) SaveModels(cfg *config.Config, archive, previous string) (agent.ModelConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.busy() {
		return s.cfg.Models, runner.ErrBusy
	}
	if err := config.Save(cfg); err != nil {
		return s.cfg.Models, err
	}
	loaded, err := config.Load()
	if err != nil {
		return s.cfg.Models, err
	}
	models := agent.ModelConfig{Flash: agent.ModelEntry(loaded.Flash), Pro: agent.ModelEntry(loaded.Pro)}
	caps := Settings().ModelCaps
	for _, entry := range []*agent.ModelEntry{&models.Flash, &models.Pro} {
		entry.Vision = caps[modelCapKey(*entry)].Vision
	}
	s.cfg.Models = models
	tools.SetWriteContentLimit(agent.WriteContentLimitFor(models))
	s.probeVision()
	s.emit(Update{Kind: "models", Flash: models.Flash.Model, Pro: models.Pro.Model, State: State{Pin: s.state.Pin}})
	if archive != "" {
		if err := config.SaveProvider(archive, cfg); err != nil {
			s.notice(err.Error())
		} else if previous != "" && previous != archive {
			if err := config.DeleteProvider(previous); err != nil {
				s.notice(err.Error())
			}
		}
	}
	return models, nil
}

func (s *Service) SetReasoning(role, field, value string) (agent.ModelConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.cfg.Models, runner.ErrBusy
	}
	next := s.cfg.Models
	entry := &next.Flash
	if role == "pro" {
		entry = &next.Pro
	}
	switch field {
	case "thinking":
		entry.Thinking = value
	case "effort":
		entry.ReasoningEffort = value
	default:
		return next, errors.New("invalid reasoning field")
	}
	cfg, err := config.Load()
	if err != nil {
		return s.cfg.Models, err
	}
	cfg.Flash = config.ModelEntry(next.Flash)
	cfg.Pro = config.ModelEntry(next.Pro)
	if err := config.Save(cfg); err != nil {
		return s.cfg.Models, err
	}
	s.cfg.Models = next
	return next, nil
}
