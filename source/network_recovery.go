package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

// A failed route may also mean HTTP 5xx or malformed content. Only an
// explicit transport interruption puts a download back on the timer.
var errDisconnected = fmt.Errorf("connection interrupted: %w", errRouteNetwork)

// The Bili bridge, attachments and parallel pictures expose safe messages
// instead of the underlying request error. Keep the signal local to one
// attempt. Never persist errors, request addresses or remaining timers.
type connectionKey struct{}
type connectionWatch struct {
	interrupted, blocked atomic.Bool
	reason               atomic.Value
}

func watchConnection(ctx context.Context) (context.Context, *connectionWatch) {
	w := new(connectionWatch)
	return context.WithValue(ctx, connectionKey{}, w), w
}

func noteConnection(ctx context.Context, err error) {
	w, _ := ctx.Value(connectionKey{}).(*connectionWatch)
	if w == nil || err == nil {
		return
	}
	var issue resolveIssue
	if errors.As(err, &issue) {
		w.reason.Store(string(issue))
	}
	var dns *net.DNSError
	var op *net.OpError
	switch {
	case errors.As(err, &dns) && dns.IsNotFound:
		return
	case errors.Is(err, issueNetwork), errors.Is(err, issueTimeout), errors.Is(err, context.DeadlineExceeded), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &op), errors.As(err, &dns):
		w.interrupted.Store(true)
	case errors.Is(err, issueDenied), errors.Is(err, issueLogin), errors.Is(err, issueMissing), errors.Is(err, issueLimited), errors.Is(err, issueLater), errors.Is(err, issueProtected):
		w.blocked.Store(true)
	}
}

func (w *connectionWatch) lost() bool { return w.interrupted.Load() && !w.blocked.Load() }

// The batch loop owns a single alarm, regardless of the number of waiting
// links. Retrying the requested media itself requires no third-party probes.
type recoveryQueue struct {
	due    map[int]time.Time
	rounds map[int]int
	alarm  *time.Timer
}

func (q *recoveryQueue) park(s *view) {
	if q.due == nil {
		q.due = make(map[int]time.Time)
		q.rounds = make(map[int]int)
	}
	delays := [...]int{3, 8, 15, 30, 60}
	round := q.rounds[s.Link]
	seconds := delays[round]
	q.rounds[s.Link] = min(round+1, len(delays)-1)
	s.Status, s.Speed, s.ETA = "reconnecting", 0, 0
	if transientStorage(s.Issue) {
		s.Message = fmt.Sprintf("%s %d 秒后重新检查。", storageAdvice(s.Issue), seconds)
	} else {
		s.Issue = "network"
		s.Message = fmt.Sprintf("网络连接中断，%d 秒后自动重试。", seconds)
	}
	q.due[s.Link] = time.Now().Add(time.Duration(seconds) * time.Second)
	q.reset()
}
func (q *recoveryQueue) forget(link int) {
	delete(q.rounds, link)
	if _, ok := q.due[link]; ok {
		delete(q.due, link)
		q.reset()
	}
}
func (q *recoveryQueue) reset() {
	var next time.Time
	for _, at := range q.due {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	if next.IsZero() {
		q.stop()
		return
	}
	if q.alarm == nil {
		q.alarm = time.NewTimer(time.Until(next))
	} else {
		q.alarm.Reset(time.Until(next))
	}
}
func (q *recoveryQueue) stop() {
	if q.alarm != nil {
		q.alarm.Stop()
		q.alarm = nil
	}
}
func (q *recoveryQueue) wake() <-chan time.Time {
	if q.alarm == nil {
		return nil
	}
	return q.alarm.C
}
func (q *recoveryQueue) signal(waiting []view) {
	// Only wake jobs already waiting in this run. No new jobs or retries
	// may be created by a power/device notification.
	for link := range q.due {
		q.due[link] = time.Time{}
	}
	q.resume(waiting)
}
func (q *recoveryQueue) resume(waiting []view) {
	now := time.Now()
	for i, s := range waiting {
		if at, ok := q.due[s.Link]; ok && !at.After(now) && s.Status == "reconnecting" {
			waiting[i].Status, waiting[i].Message = "queued", ""
			delete(q.due, s.Link)
		}
	}
	q.reset()
}

// Keep only a bounded tail of machine diagnostics in memory, isolated from
// the JSON metadata stream. No stderr is copied to the UI or checkpoints.
type extractorFailure []byte

func (r *extractorFailure) Write(b []byte) (int, error) {
	const limit = 8192
	n := len(b)
	if n > limit {
		b = b[n-limit:]
	}
	if excess := len(*r) + len(b) - limit; excess > 0 {
		*r = (*r)[excess:]
	}
	*r = append(*r, b...)
	return n, nil
}
func (r extractorFailure) observe(ctx context.Context) {
	noteConnection(ctx, ctx.Err())
	for _, line := range strings.Split(string(r), "\n") {
		if strings.HasPrefix(line, "ERROR:") {
			_, issue := websiteFailure(line, "")
			noteConnection(ctx, issue)
		}
	}
}

type mediaIdleReader struct {
	src     io.Reader
	timer   *time.Timer
	timeout time.Duration
}

func (r *mediaIdleReader) Read(p []byte) (int, error) {
	r.timer.Reset(r.timeout)
	defer r.timer.Stop()
	return r.src.Read(p)
}
