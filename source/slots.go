package main

import (
	"slices"
	"sync"
	"sync/atomic"
)

// The session shares one budget across batches. Lowering it lets current
// transfers drain. Give the next free slot to the least represented batch,
// then the least recently served batch. Keep FIFO order within a batch.
type transferSlots struct {
	coalesce     bool
	background   atomic.Bool
	mu           sync.Mutex
	limit, used  int
	turn         uint64
	nextPriority uint64
	bandwidth    mediaBudget
	policy       schedulePolicy
	running      map[string]int
	last         map[string]uint64
	queue        []*slot
}

type slot struct {
	pool     *transferSlots
	id       string
	ready    chan struct{}
	granted  bool
	priority uint64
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
	p.limit = n
	p.bandwidth.configure(int64(rateKiB) * 1024)
	p.dispatch()
}

func (p *transferSlots) reserve(id string) *slot {
	t, _ := p.requestSlot(id, false)
	return t
}

func (p *transferSlots) requestSlot(id string, first bool) (*slot, uint64) {
	t := p.requestTarget(id, "", first)
	return t, t.priority
}
func (p *transferSlots) requestTarget(id, target string, first bool) *slot {
	p.mu.Lock()
	defer p.mu.Unlock()
	if target != "" {
		a := &p.policy
		if a.target == nil {
			a.target = make(map[string]string)
			a.volumes = make(map[string]*writeLoad)
		}
		a.target[id] = target
		if a.volumes[target] == nil {
			a.volumes[target] = &writeLoad{}
		}
	}
	t := &slot{pool: p, id: id, ready: make(chan struct{})}
	if first {
		p.nextPriority++
		t.priority = p.nextPriority
	}
	p.queue = append(p.queue, t)
	p.dispatch()
	return t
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
	defer p.sampleWhenActive()
	for p.used < p.effective() && len(p.queue) > 0 {
		best := -1
		for i, s := range p.queue {
			if !p.allow(s.id) {
				continue
			}
			if best < 0 {
				best = i
				continue
			}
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
		if best < 0 {
			return
		}
		s := p.queue[best]
		if v := p.volume(s.id); v != nil {
			v.running++
		}
		p.queue = slices.Delete(p.queue, best, best+1)
		p.used++
		p.running[s.id]++
		p.turn++
		p.last[s.id] = p.turn
		s.granted = true
		close(s.ready)
	}
}

// Called exactly once when a worker leaves, including a cancelled waiter.
func (s *slot) release() {
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	if s.granted {
		if v := p.volume(s.id); v != nil {
			v.running--
		}
		p.running[s.id]--
		p.used--
	} else if i := slices.Index(p.queue, s); i >= 0 {
		p.queue = slices.Delete(p.queue, i, i+1)
	}
	if p.running[s.id] == 0 && !slices.ContainsFunc(p.queue, func(other *slot) bool { return other.id == s.id }) {
		delete(p.running, s.id)
		delete(p.last, s.id)
		target := p.policy.target[s.id]
		delete(p.policy.target, s.id)
		active := false
		for _, name := range p.policy.target {
			if name == target {
				active = true
				break
			}
		}
		if !active {
			delete(p.policy.volumes, target)
		}
	}
	p.dispatch()
}
