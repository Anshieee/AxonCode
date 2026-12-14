package app

import "sync"

// Each adapter drains its own ordered mailbox. An idle renderer cannot stall
// an approval, another adapter, or the runner's session writes.
type Subscription struct {
	service *Service
	mu      sync.Mutex
	queue   []Update
	ready   chan struct{}
	done    chan struct{}
}

func (s *Service) Subscribe() *Subscription {
	s.mu.Lock()
	defer s.mu.Unlock()
	sub := &Subscription{service: s, ready: make(chan struct{}, 1), done: make(chan struct{})}
	if s.closed {
		sub.stop()
		return sub
	}
	s.listeners[sub] = struct{}{}
	sub.push(Update{Kind: "loaded", State: s.snapshot()})
	if s.waiting != nil {
		sub.push(*s.waiting)
	}
	if len(s.queue) > 0 {
		sub.push(Update{Kind: "queued", Queue: s.queued()})
	}
	if s.state.Compacting {
		sub.push(Update{Kind: "compacting"})
	}
	if s.cfg.Session != nil {
		sub.push(Update{Kind: "sessions", Sessions: s.cfg.Session.ListConversations(), State: State{Pending: s.state.Pending}})
	}
	return sub
}

func (s *Service) emit(u Update) {
	for sub := range s.listeners {
		sub.push(u)
	}
}

func (sub *Subscription) push(u Update) {
	sub.mu.Lock()
	sub.queue = append(sub.queue, u)
	sub.mu.Unlock()
	select {
	case sub.ready <- struct{}{}:
	default:
	}
}

func (sub *Subscription) Next() (Update, bool) {
	for {
		sub.mu.Lock()
		if len(sub.queue) > 0 {
			u := sub.queue[0]
			sub.queue[0] = Update{}
			sub.queue = sub.queue[1:]
			sub.mu.Unlock()
			return u, true
		}
		sub.mu.Unlock()
		select {
		case <-sub.ready:
		case <-sub.done:
			return Update{}, false
		}
	}
}

func (sub *Subscription) stop() { close(sub.done) }
func (sub *Subscription) Close() {
	s := sub.service
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.listeners[sub]; ok {
		delete(s.listeners, sub)
		sub.stop()
	}
}
