package main

import (
	"context"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only the ordinary download pool opts into sampling. All fields below
// belong to transferSlots.mu. In-flight slots and their bandwidth meter
// survive changes of preference, pressure and cap.
type schedulePolicy struct {
	mode                               string
	timer                              *time.Timer
	previous                           systemTimeSample
	total, lastSpeed                   int64
	ceiling, healthy, pressed, retries int
	reason, signal                     string
	target                             map[string]string
	volumes                            map[string]*writeLoad
	work                               int
	changed                            chan struct{}
}
type writeLoad struct {
	running, work, slow, healthy int
	stalled, limited             bool
	since                        map[*time.Time]struct{}
}
type loadSample struct {
	valid, memory, busy bool
	bytes               int64
}
type systemTimeSample struct{ idle, kernel, user uint64 }

var clockProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetSystemTimes")
var memoryProc = windows.NewLazySystemDLL("kernel32.dll").NewProc("GlobalMemoryStatusEx")

func systemLoad(prev *systemTimeSample) loadSample {
	var m struct {
		Length, Load                                                     uint32
		Total, Available, Page, FreePage, Virtual, FreeVirtual, Extended uint64
	}
	m.Length = uint32(unsafe.Sizeof(m))
	var s loadSample
	if ok, _, _ := memoryProc.Call(uintptr(unsafe.Pointer(&m))); ok != 0 && m.Total != 0 {
		s.valid = true
		s.memory = m.Load >= 92 || m.Available < 768<<20
	}
	var c systemTimeSample
	if ok, _, _ := clockProc.Call(uintptr(unsafe.Pointer(&c.idle)), uintptr(unsafe.Pointer(&c.kernel)), uintptr(unsafe.Pointer(&c.user))); ok != 0 {
		if prev.kernel > 0 && c.kernel >= prev.kernel && c.user >= prev.user && c.idle >= prev.idle {
			total := c.kernel - prev.kernel + c.user - prev.user
			if total > 0 && c.idle-prev.idle <= total {
				s.valid = true
				s.busy = (c.idle-prev.idle)*100 < total*10
			}
		}
		*prev = c
	}
	return s
}
func scheduleMode(s string) string {
	switch s {
	case "performance", "eco":
		return s
	}
	return "balanced"
}
func (p *transferSlots) setPolicy(cap, rate int, mode string) {
	if cap < 1 || cap > maxConcurrency || rate < 0 || rate > 1048576 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limit = cap
	p.bandwidth.configure(int64(rate) * 1024)
	p.changeMode(mode)
}
func (p *transferSlots) setMode(mode string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.changeMode(mode)
}
func (p *transferSlots) changeMode(mode string) {
	a := &p.policy
	mode = scheduleMode(mode)
	if a.mode != mode {
		a.mode = mode
		a.ceiling = a.initial()
		if a.reason != "" {
			a.ceiling = min(a.ceiling, max(1, p.used))
		}
		a.healthy, a.pressed, a.lastSpeed = 0, 0, 0
	}
	p.wakeWork()
	p.dispatch()
}
func (a *schedulePolicy) initial() int {
	switch a.mode {
	case "balanced":
		return 3
	case "eco":
		return 2
	}
	return maxConcurrency
}
func (p *transferSlots) effective() int {
	if p.policy.mode == "" {
		return p.limit
	}
	return min(p.limit, max(1, p.policy.ceiling))
}
func (p *transferSlots) sampleWhenActive() {
	a := &p.policy
	if a.mode == "" {
		return
	}
	if p.used == 0 && len(p.queue) == 0 {
		if a.timer != nil {
			a.timer.Stop()
		}
		*a = schedulePolicy{mode: a.mode, ceiling: a.initial()}
		return
	}
	if a.timer != nil {
		return
	}
	if a.previous.kernel == 0 {
		systemLoad(&a.previous)
		a.total = p.bandwidth.transferred.Load()
	}
	var alarm *time.Timer
	alarm = time.AfterFunc(2*time.Second, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.policy.timer != alarm {
			return
		}
		p.policy.timer = nil
		s := systemLoad(&a.previous)
		total := p.bandwidth.transferred.Load()
		s.bytes = total - a.total
		a.total = total
		p.observeLocked(s)
	})
	a.timer = alarm
}
func (p *transferSlots) observe(s loadSample) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.observeLocked(s)
}
func (p *transferSlots) observeLocked(s loadSample) {
	a := &p.policy
	for _, v := range a.volumes {
		for begin := range v.since {
			if time.Since(*begin) > 750*time.Millisecond {
				v.stalled = true
				break
			}
		}
		if v.stalled {
			v.healthy = 0
			v.slow++
			if v.slow >= 2 {
				v.limited = true
			}
		} else {
			v.slow = 0
			v.healthy++
			if v.healthy >= 3 {
				v.limited = false
			}
		}
		v.stalled = false
	}
	reason := ""
	switch {
	case s.memory:
		reason = "memory-pressure"
	case a.retries >= 2:
		reason = "retry-pressure"
	case s.busy && a.mode != "performance":
		reason = "cpu-pressure"
	}
	a.retries = 0
	if reason != "" {
		a.healthy = 0
		if a.signal != reason {
			a.pressed = 0
		}
		a.pressed++
		if a.pressed >= 2 {
			a.reason = reason
			a.ceiling = max(1, p.effective()-1)
			a.pressed = 0
		}
	} else {
		a.pressed = 0
		a.healthy++
		cap := maxConcurrency
		if a.mode == "eco" {
			cap = 2
		}
		if !s.valid {
			a.healthy = 0
		}
		switch {
		case a.reason != "" && a.healthy >= 3:
			a.ceiling = min(cap, a.ceiling+1)
			if a.ceiling >= min(p.limit, cap) {
				a.reason = ""
			}
			a.healthy = 0
		case a.reason == "" && a.mode == "balanced" && s.valid && len(p.queue) > 0 && p.used >= p.effective():
			// Give another transfer a chance if throughput remains useful.
			// Do not sit on the initial ceiling if the source reports no speed.
			if s.bytes > 0 && s.bytes >= a.lastSpeed*9/10 || a.healthy >= 3 {
				a.ceiling = min(cap, a.ceiling+1)
				a.healthy = 0
			}
		}
	}
	a.signal = reason
	a.lastSpeed = s.bytes
	p.wakeWork()
	p.dispatch()
}
func (p *transferSlots) volume(id string) *writeLoad {
	a := &p.policy
	return a.volumes[a.target[id]]
}
func (p *transferSlots) noteRetry() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.policy.retries++
}
func (p *transferSlots) observeWrite(id string, d time.Duration) {
	if p == nil || d < 750*time.Millisecond {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if v := p.volume(id); v != nil {
		v.stalled = true
	}
}

// Track an outstanding write or flush, including a share that never
// answers. A large, healthy copy is not slow just because it is large.
func (p *transferSlots) measureWrite(id string) func() {
	if p == nil {
		return func() {}
	}
	p.mu.Lock()
	v := p.volume(id)
	if v == nil {
		p.mu.Unlock()
		return func() {}
	}
	if v.since == nil {
		v.since = make(map[*time.Time]struct{})
	}
	started := time.Now()
	v.since[&started] = struct{}{}
	p.mu.Unlock()
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(v.since, &started)
		if time.Since(started) > 750*time.Millisecond {
			v.stalled = true
		}
	}
}
func (p *transferSlots) allow(id string) bool {
	v := p.volume(id)
	return v == nil || !v.limited || v.running == 0
}
func (p *transferSlots) fragments(id string, legacy int) int {
	if p == nil {
		return legacy
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	a := &p.policy
	if v := p.volume(id); v != nil && v.limited || a.reason != "" {
		return 1
	}
	switch a.mode {
	case "eco":
		return 3
	case "performance":
		return min(8, max(5, 28/p.effective()))
	case "balanced":
		return min(6, max(legacy, 12/p.effective()))
	}
	return legacy
}
func (p *transferSlots) wakeWork() {
	if p.policy.changed != nil {
		close(p.policy.changed)
		p.policy.changed = nil
	}
}

// Serialize heavy export, probe and publication stages under pressure.
// A waiting job must be cancellable even when the writer is blocked.
func (p *transferSlots) enterWork(ctx context.Context, id string) (func(), error) {
	if p == nil {
		return func() {}, ctx.Err()
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		a := &p.policy
		cap := maxConcurrency
		if a.mode == "balanced" {
			cap = 3
		}
		if a.mode == "eco" || a.reason != "" {
			cap = 1
		}
		v := p.volume(id)
		if a.work < cap && (v == nil || !v.limited || v.work == 0) {
			a.work++
			if v != nil {
				v.work++
			}
			p.mu.Unlock()
			return func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				a.work--
				if v != nil {
					v.work--
				}
				p.wakeWork()
			}, nil
		}
		if a.changed == nil {
			a.changed = make(chan struct{})
		}
		changed := a.changed
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (p *transferSlots) pressureFor(id string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.queue) == 0 {
		return ""
	}
	if v := p.volume(id); v != nil && v.limited {
		return "slow-storage"
	}
	if p.policy.reason != "" {
		return p.policy.reason
	}
	if p.policy.mode == "eco" && p.used < p.limit {
		return "eco-limit"
	}
	return ""
}
