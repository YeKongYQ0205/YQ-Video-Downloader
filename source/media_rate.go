package main

import (
	"context"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// One budget per application. A slot preparing, merging, waiting for a slow
// source or in retry backoff never reserves bandwidth. A FIFO of actual reads
// shares the rate in short turns, regardless of batch or configured slots.
type mediaBudget struct {
	transferred atomic.Int64
	mu          sync.Mutex
	rate        int64
	last        time.Time
	credit      float64
	queue       []chan struct{}
}

func (b *mediaBudget) accrue(now time.Time) {
	if !b.last.IsZero() && b.rate > 0 {
		elapsed := now.Sub(b.last)
		if len(b.queue) == 0 {
			elapsed = min(elapsed, 5*time.Millisecond)
		}
		b.credit += elapsed.Seconds() * float64(b.rate)
	}
	b.last = now
}

func (b *mediaBudget) wake() {
	if len(b.queue) > 0 {
		select {
		case b.queue[0] <- struct{}{}:
		default:
		}
	}
}

func (b *mediaBudget) configure(bytesPerSecond int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rate == bytesPerSecond {
		return
	}
	b.accrue(time.Now())
	b.rate = bytesPerSecond
	b.credit = min(b.credit, float64(b.rate)/40)
	b.wake()
}

func (b *mediaBudget) chunk() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rate == 0 {
		return 128 << 10
	}
	return int(max(1, min(128<<10, b.rate/12)))
}

func (b *mediaBudget) wait(ctx context.Context, n int) error {
	if n > 0 {
		b.transferred.Add(int64(n))
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rate == 0 || n <= 0 || ctx.Err() != nil {
		return ctx.Err()
	}
	turn := make(chan struct{}, 1)
	b.accrue(time.Now())
	b.queue = append(b.queue, turn)
	defer func() {
		idx := slices.Index(b.queue, turn)
		b.queue = slices.Delete(b.queue, idx, idx+1)
		if idx == 0 {
			b.wake()
		}
	}()

	for n > 0 && ctx.Err() == nil && b.rate != 0 {
		var delay <-chan time.Time
		if b.queue[0] == turn {
			b.accrue(time.Now())
			step := min(n, max(1, int(b.rate/40)))
			if b.credit >= float64(step) {
				b.credit = min(b.credit-float64(step), float64(b.rate)/40)
				n -= step
				if n > 0 && len(b.queue) > 1 {
					copy(b.queue, b.queue[1:])
					b.queue[len(b.queue)-1] = turn
					b.wake()
				}
				continue
			}
			delay = time.After(time.Duration((float64(step)-b.credit)*float64(time.Second)/float64(b.rate)) + 1)
		}
		b.mu.Unlock()
		select {
		case <-ctx.Done():
		case <-turn:
		case <-delay:
		}
		b.mu.Lock()
	}
	return ctx.Err()
}

type mediaRateKey struct{}

type pacedReader struct {
	ctx    context.Context
	src    io.Reader
	budget *mediaBudget
}

func pacedMedia(ctx context.Context, r io.Reader) io.Reader {
	budget, _ := ctx.Value(mediaRateKey{}).(*mediaBudget)
	if budget == nil {
		return r
	}
	return &pacedReader{ctx: ctx, src: r, budget: budget}
}

func (r *pacedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.src.Read(p[:min(len(p), r.budget.chunk())])
	if waitErr := r.budget.wait(r.ctx, n); waitErr != nil {
		return 0, waitErr
	}
	return n, err
}
