package main

import (
	"slices"
	"sync"
)

// The session shares one budget across batches. Lowering it lets current
// transfers drain. Give the next free slot to the least represented batch,
// then the least recently served batch. Keep FIFO order within a batch.
type transferSlots struct {
	mu           sync.Mutex
	limit, used  int
	turn         uint64
	nextPriority uint64
	rateBytes    int64
	running      map[string]int
	last         map[string]uint64
	queue        []*slot
}

type slot struct {
	pool      *transferSlots
	id        string
	ready     chan struct{}
	granted   bool
	priority  uint64
	rateBytes int64
}

func newSlots(limit int) *transferSlots {
	return &transferSlots{limit: max(1, min(limit, maxConcurrency)), running: make(map[string]int), last: make(map[string]uint64)}
}

func (p *transferSlots) resize(n int) {
	if n < 1 || n > maxConcurrency {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limit = n
	p.dispatch()
}

func (p *transferSlots) configure(n, rateKiB int) {
	if n < 1 || n > maxConcurrency || rateKiB < 0 || rateKiB > 1048576 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limit, p.rateBytes = n, int64(rateKiB)*1024
	p.dispatch()
}

func (p *transferSlots) reserve(id string) *slot {
	t, _ := p.requestSlot(id, false)
	return t
}

func (p *transferSlots) requestSlot(id string, first bool) (*slot, uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := &slot{pool: p, id: id, ready: make(chan struct{})}
	if first {
		p.nextPriority++
		t.priority = p.nextPriority
	}
	p.queue = append(p.queue, t)
	p.dispatch()
	return t, t.priority
}

// A request can cross the worker's grant in flight. Never revoke a
// grant, including while the user reduces the global concurrency cap.
func (s *slot) promote() uint64 {
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.granted || !slices.Contains(p.queue, s) {
		return 0
	}
	p.nextPriority++
	s.priority = p.nextPriority
	return s.priority
}

func (p *transferSlots) dispatch() {
	for p.used < p.limit && len(p.queue) > 0 {
		best := 0
		for i, s := range p.queue {
			if s.priority != p.queue[best].priority {
				if s.priority > p.queue[best].priority {
					best = i
				}
				continue
			}
			a, b := s.id, p.queue[best].id
			if p.running[a] < p.running[b] || p.running[a] == p.running[b] && p.last[a] < p.last[b] {
				best = i
			}
		}
		s := p.queue[best]
		p.queue = slices.Delete(p.queue, best, best+1)
		p.used++
		p.running[s.id]++
		p.turn++
		p.last[s.id] = p.turn
		s.granted = true
		// A media process has a fixed rate for its lifetime. Capture the
		// current share on grant, not when its batch joined the queue.
		s.rateBytes = p.rateBytes / int64(p.limit)
		close(s.ready)
	}
}

// Called exactly once when a worker leaves, including a cancelled waiter.
func (s *slot) release() {
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.granted {
		p.running[s.id]--
		p.used--
	} else if i := slices.Index(p.queue, s); i >= 0 {
		p.queue = slices.Delete(p.queue, i, i+1)
	}
	if p.running[s.id] == 0 && !slices.ContainsFunc(p.queue, func(other *slot) bool { return other.id == s.id }) {
		delete(p.running, s.id)
		delete(p.last, s.id)
	}
	p.dispatch()
}
