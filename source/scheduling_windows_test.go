package main

import (
	"context"
	"slices"
	"testing"
	"time"
)

func slotReady(s *slot) bool {
	select {
	case <-s.ready:
		return true
	default:
		return false
	}
}

func TestSwitchSchedulingPolicyInFlight(t *testing.T) {
	p := newSlots(2)
	p.setPolicy(2, 0, "bogus")
	if p.policy.mode != "balanced" {
		t.Fatal("invalid legacy preference")
	}
	a, b, c, d := p.reserve("A"), p.reserve("A"), p.reserve("B"), p.reserve("C")
	if !slotReady(a) || !slotReady(b) || slotReady(c) || slotReady(d) {
		t.Fatal("cap")
	}
	p.setPolicy(3, 1024, "performance")
	if !slotReady(c) || slotReady(d) || p.bandwidth.rate != 1<<20 {
		t.Fatal("switch did not fill free slot")
	}
	p.setPolicy(2, 0, "eco")
	if !slotReady(c) || slotReady(d) {
		t.Fatal("existing grant revoked")
	}
	a.release()
	if slotReady(d) {
		t.Fatal("over-issued after lowering cap")
	}
	b.release()
	if !slotReady(d) {
		t.Fatal("other batches starved")
	}
	p.setPolicy(9, -1, "performance")
	if p.limit != 2 || p.policy.mode != "eco" {
		t.Fatal("invalid preference changed policy")
	}
	c.release()
	d.release()
	if p.queueSignal() != "queue-idle" || p.policy.timer != nil {
		t.Fatal("idle sampler")
	}
}

func TestScheduleSustainedPressureAndGradualRecovery(t *testing.T) {
	p := newSlots(5)
	p.setMode("performance")
	var active []*slot
	for range 6 {
		active = append(active, p.reserve("a"))
	}
	defer func() {
		for _, s := range active {
			s.release()
		}
	}()
	critical := loadSample{memory: true, valid: true}
	calm := loadSample{valid: true}
	for range 4 {
		p.observe(critical)
		p.observe(calm)
	}
	if p.effective() != 5 {
		t.Fatal("transient spikes throttled")
	}
	p.observe(critical)
	p.observe(critical)
	if p.effective() != 4 || p.queueSignal() != "memory-pressure" {
		t.Fatal("memory pressure ignored")
	}
	p.observe(calm)
	p.observe(loadSample{})
	p.observe(calm)
	if p.effective() != 4 {
		t.Fatal("unreliable sample counted as recovery")
	}
	for range 3 {
		p.observe(calm)
	}
	if p.effective() != 5 || p.queueSignal() != "queue-full" {
		t.Fatal("no recovery")
	}
	p.setMode("balanced")
	for range 2 {
		p.observe(loadSample{busy: true, valid: true})
	}
	if p.queueSignal() != "cpu-pressure" || p.effective() >= 5 {
		t.Fatal("CPU signal lost")
	}
	for range 12 {
		p.observe(loadSample{})
	}
	if p.effective() < 1 {
		t.Fatal("missing sample disabled transfers")
	}
}

func TestSlowDestinationLeavesOtherDrivesRunnable(t *testing.T) {
	p := newSlots(3)
	p.setMode("performance")
	a := p.requestTarget("a", "volume-one", false)
	b := p.requestTarget("b", "volume-one", false)
	c := p.requestTarget("c", "volume-two", false)
	for range 2 {
		p.observeWrite("a", time.Second)
		p.observe(loadSample{valid: true})
	}
	x := p.requestTarget("x", "volume-one", true)
	y := p.requestTarget("y", "volume-two", false)
	if p.queueSignal() != "slow-storage" {
		t.Fatal("missing write pressure")
	}
	b.release()
	if slotReady(x) || !slotReady(y) {
		t.Fatal("slow volume blocked a healthy one")
	}
	a.release()
	if !slotReady(x) {
		t.Fatal("pinned task did not proceed")
	}
	c.release()
	x.release()
	y.release()
	if len(p.running) != 0 || len(p.policy.target) != 0 {
		t.Fatal("stale targets")
	}
}

func TestSchedulingFragmentsAndCancellableMediaWork(t *testing.T) {
	p := newSlots(5)
	p.setMode("eco")
	first, second, third := p.reserve("a"), p.reserve("b"), p.reserve("c")
	defer first.release()
	defer second.release()
	defer third.release()
	if slotReady(third) {
		t.Fatal("low resource exceeded initial budget")
	}
	job := newTask([]string{"x", "y", "z"})
	job.pool = p
	job.Concurrency = 5
	fragments := func() string {
		args := downloadBase(locations{}, job, 0)
		return args[slices.Index(args, "--concurrent-fragments")+1]
	}
	if fragments() != "3" {
		t.Fatal("eco fragments")
	}
	leave, e := p.enterWork(t.Context(), "a")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	wait := make(chan error, 1)
	go func() {
		done, e := p.enterWork(ctx, "b")
		if e == nil {
			done()
		}
		wait <- e
	}()
	select {
	case <-wait:
		t.Fatal("overlap heavy jobs in eco")
	case <-time.After(25 * time.Millisecond):
	}
	cancel()
	if <-wait != context.Canceled {
		t.Fatal("waiting work ignored pause")
	}
	p.setMode("performance")
	if !slotReady(third) || fragments() == "3" {
		t.Fatal("next jobs did not adopt new preference")
	}
	leave()
}
