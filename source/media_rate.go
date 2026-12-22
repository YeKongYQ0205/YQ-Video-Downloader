package main

import (
	"context"
	"io"
	"time"
)

type mediaRateKey struct{}

type pacedReader struct {
	ctx  context.Context
	src  io.Reader
	rate int64
	next time.Time
}

// Direct downloads use the same slot budget as the external downloader.
// Bound each delay to keep progress and cancellation responsive even at a
// very low rate. Do not accrue a burst allowance during idle time.
func pacedMedia(ctx context.Context, r io.Reader) io.Reader {
	rate, _ := ctx.Value(mediaRateKey{}).(int64)
	if rate <= 0 {
		return r
	}
	return &pacedReader{ctx: ctx, src: r, rate: rate}
}

func (r *pacedReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	start := time.Now()
	chunk := min(int64(len(p)), max(1, r.rate/5))
	n, err := r.src.Read(p[:chunk])
	if n == 0 {
		return 0, err
	}
	if r.next.Before(start) {
		r.next = start
	}
	r.next = r.next.Add(time.Duration(int64(n) * int64(time.Second) / r.rate))
	if delay := time.Until(r.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-r.ctx.Done():
			return 0, r.ctx.Err()
		case <-timer.C:
		}
	}
	return n, err
}
