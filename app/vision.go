package app

import (
	"context"

	"axoncode/agent"
)

func modelCapKey(e agent.ModelEntry) string {
	return e.Model + "@" + e.BaseURL
}

// distinctModelEntries 取 flash / pro 两个 entry 去重(常见两者同供应商,key 相同时只算一个)。
func distinctModelEntries(models agent.ModelConfig) []agent.ModelEntry {
	var out []agent.ModelEntry
	seen := map[string]bool{}
	for _, e := range []agent.ModelEntry{models.Flash, models.Pro} {
		if e.Model == "" {
			continue
		}
		k := modelCapKey(e)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	return out
}

// probeVision is called under the service lock. Late probes from old providers
// must not overwrite a runtime rejection or a newer configuration.
func (s *Service) probeVision() {
	if s.stopProbe != nil {
		s.stopProbe()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.stopProbe = cancel
	for _, entry := range distinctModelEntries(s.cfg.Models) {
		key := modelCapKey(entry)
		go func() {
			vision, err := agent.ProbeVision(ctx, entry)
			if err != nil {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if !s.closed && ctx.Err() == nil {
				s.setVision(key, vision)
			}
		}()
	}
}

func (s *Service) setVision(key string, value bool) {
	for _, e := range []*agent.ModelEntry{&s.cfg.Models.Flash, &s.cfg.Models.Pro} {
		if modelCapKey(*e) == key {
			e.Vision = value
		}
	}
	UpdateSettings(func(m *Preferences) {
		if m.ModelCaps == nil {
			m.ModelCaps = map[string]ModelCaps{}
		}
		m.ModelCaps[key] = ModelCaps{Vision: value}
	})
}
