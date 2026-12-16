package lsp

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

func serverLimit() int {
	n, err := strconv.Atoi(os.Getenv("AXONCODE_LSP_MAX_SERVERS"))
	if err != nil || n < 1 {
		return 4
	}
	return n
}

func idleTimeout() time.Duration {
	d, err := time.ParseDuration(os.Getenv("AXONCODE_LSP_IDLE_TIMEOUT"))
	if err != nil || d <= 0 {
		return 10 * time.Minute
	}
	return d
}

const (
	starting = "starting"
	busy     = "busy"
	idle     = "idle"
	stopping = "stopping"
	backoff  = "backoff"
)

// Manager.mu protects admission and all worker metadata. Only serve touches
// the client. A buffered mailbox holds exactly one reserved request.
type worker struct {
	dir       string // original workspace-relative spelling, independent of the folded key
	jobs      chan *request
	phase     string
	idleSince time.Time
	failure   error
	retryAt   time.Time
}

// schedule runs under mu. Skip blocked keys without reordering requests for
// the same key. A retiring server keeps its slot through cmd.Wait.
func (m *Manager) schedule() {
	if m.ctx.Err() != nil {
		return
	}
	used, closing := 0, 0
	now := time.Now()
	for key, w := range m.workers {
		// The deadline determines eligibility even if the cleanup goroutine is delayed.
		if w.phase == backoff && !now.Before(w.retryAt) {
			delete(m.workers, key)
			continue
		}
		if w.phase != backoff {
			used++
		}
		if w.phase == stopping {
			closing++
		}
	}
	// Prefer keeping servers needed later in this batch, but never let
	// newer requests prevent the oldest waiting key from getting a slot.
	wanted := make(map[projectKey]bool)
	for _, r := range m.pending {
		if r.ctx.Err() == nil {
			wanted[r.key] = true
		}
	}
	missing := make(map[projectKey]bool)
	waiting := m.pending[:0]
	for _, r := range m.pending {
		if r.ctx.Err() != nil {
			continue
		}
		w := m.workers[r.key]
		switch {
		case w != nil && w.phase == idle:
			w.phase = busy
			w.jobs <- r
		case r.q.ActiveOnly && (w == nil || w.phase == stopping || w.phase == backoff):
			r.reply <- response{}
		case w != nil && w.phase == backoff:
			r.reply <- response{err: w.failure}
		case w == nil && used < m.limit:
			w = &worker{dir: r.dir, jobs: make(chan *request, 1), phase: starting}
			m.workers[r.key] = w
			used++
			w.jobs <- r
			m.wg.Go(func() { m.serve(r.key, w) })
		default:
			waiting = append(waiting, r)
			if w == nil && !missing[r.key] {
				// Multiple waiters for one new key need only one slot. Count
				// shutdowns already in flight before retiring another client.
				missing[r.key] = true
				if len(missing) > closing && m.evictOldestIdle(wanted) {
					closing++
				}
			}
		}
	}
	clear(m.pending[len(waiting):])
	m.pending = waiting
}

func (m *Manager) evictOldestIdle(wanted map[projectKey]bool) bool {
	var oldest *worker
	var reserved bool
	for key, candidate := range m.workers {
		if candidate.phase != idle {
			continue
		}
		needed := wanted[key]
		if oldest == nil || (reserved && !needed) || (reserved == needed && candidate.idleSince.Before(oldest.idleSince)) {
			oldest, reserved = candidate, needed
		}
	}
	if oldest == nil {
		return false
	}
	oldest.phase = stopping
	close(oldest.jobs)
	return true
}

func (m *Manager) serve(key projectKey, w *worker) {
	var s serverState
	r := <-w.jobs
	for r != nil {
		items, err := m.run(w, &s, r)
		if s.client == nil {
			m.retire(key, w, s.failure)
			r.reply <- response{items, err}
			return
		}
		m.mu.Lock()
		w.phase = idle
		w.idleSince = time.Now()
		m.schedule()
		m.mu.Unlock()
		r.reply <- response{items, err}
		r = m.next(w, &s)
	}
	if s.client != nil {
		s.client.close()
	}
	m.retire(key, w, s.failure)
}

// A timeout or disconnect can race with assignment. Once reserved under mu,
// the request belongs to this worker, even if the timer fired first.
func (m *Manager) next(w *worker, s *serverState) *request {
	timer := time.NewTimer(m.idleTimeout)
	defer timer.Stop()
	select {
	case r := <-w.jobs:
		return r
	case <-m.ctx.Done():
		return nil
	case <-timer.C:
	case <-s.client.conn.DisconnectNotify():
	}
	m.mu.Lock()
	if w.phase == busy {
		m.mu.Unlock()
		return <-w.jobs
	}
	w.phase = stopping
	m.mu.Unlock()
	if s.client.disconnected() {
		s.failed(errDisconnected)
	}
	return nil
}

func (m *Manager) retire(key projectKey, w *worker, failure error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if failure != nil && m.ctx.Err() == nil {
		// Retain only the failure for this key. The process slot is free.
		w.phase = backoff
		w.failure = failure
		w.retryAt = time.Now().Add(m.retryDelay)
		m.wg.Go(func() { m.clearBackoff(key, w) })
	} else {
		delete(m.workers, key)
	}
	m.schedule()
}

func (m *Manager) clearBackoff(key projectKey, w *worker) {
	select {
	case <-time.After(time.Until(w.retryAt)):
	case <-m.ctx.Done():
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// A retry may already have replaced this worker.
	if m.workers[key] == w {
		delete(m.workers, key)
	}
}

// ServerStatus is a snapshot. Reading it never starts or keeps a server alive.
type ServerStatus struct {
	Server, Root, Phase string
	Queued              int
	RetryAt             time.Time
}

func (m *Manager) Status() []ServerStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := make(map[projectKey]ServerStatus)
	now := time.Now()
	for k, w := range m.workers {
		if w.phase == backoff && !now.Before(w.retryAt) {
			continue
		}
		entries[k] = ServerStatus{Server: k.server, Root: w.dir, Phase: w.phase, RetryAt: w.retryAt}
	}
	for _, r := range m.pending {
		entry, ok := entries[r.key]
		if !ok {
			entry = ServerStatus{Server: r.key.server, Root: r.dir, Phase: "queued"}
		}
		entry.Queued++
		entries[r.key] = entry
	}
	out := make([]ServerStatus, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b ServerStatus) int {
		if a.Server != b.Server {
			return strings.Compare(a.Server, b.Server)
		}
		return strings.Compare(a.Root, b.Root)
	})
	return out
}
