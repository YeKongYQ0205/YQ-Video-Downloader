package main

import (
	"context"
	"time"
)

// A control frame between passes. Row numbers are always zero-based.
const startRetryRound = -1

// Other callers (search, attachments and downloads) own their own retries.
type resolutionPassKey struct{}

// Only this coordinator mutates the remaining queue and its concurrency limit.
// Publish each row once, as soon as it has a definitive result. A retry is a
// new inspection of the original target, never a replay of completed rows.
func resolveTargets(ctx context.Context, targets []inspectionTarget, concurrency int,
	probe func(context.Context, videoTarget) inspection, accept func(inspectionUpdate)) {
	delays := [...]time.Duration{time.Second, 3 * time.Second, 5 * time.Second}
	ctx = context.WithValue(ctx, resolutionPassKey{}, true)
	ceiling := min(max(1, concurrency), maxConcurrency)
	limit := ceiling
	type reply struct {
		job    inspectionTarget
		result inspection
	}
	replies := make(chan reply, limit)
	for pass := 0; len(targets) > 0 && ctx.Err() == nil; pass++ {
		if pass > 0 {
			accept(inspectionUpdate{number: startRetryRound})
			// No shared search slot or browser reader is held while waiting.
			select {
			case <-ctx.Done():
				return
			case <-time.After(delays[pass-1]):
			}
			ceiling = min(ceiling, 2)
			limit = min(limit, ceiling)
		}
		// Share one lookup per BV within a pass, including a failed lookup.
		// A subsequent pass must be able to recover from the shared error.
		round := withBiliDetails(ctx, targets)
		var retry []inspectionTarget
		running, consecutive, healthy := 0, 0, 0
		for len(targets) > 0 || running > 0 {
			for running < limit && len(targets) > 0 && ctx.Err() == nil {
				job := targets[0]
				targets = targets[1:]
				running++
				go func() { replies <- reply{job, probe(round, job.target)} }()
			}
			if running == 0 {
				return
			}
			r := <-replies
			running--
			if ctx.Err() != nil {
				// Drain active workers before leaving. They observe the same cancellation.
				continue
			}
			temporary := r.result.issue.temporary() && r.result.warning != "" && len(r.result.rows) == 0
			if temporary {
				consecutive++
			} else {
				consecutive = 0
			}
			limited := r.result.issue == issueLimited || r.result.issue == issueLater
			if consecutive >= 2 || limited {
				limit = max(1, limit/2)
				consecutive = 0
			}
			// A short outage should not leave a long list running serially.
			// An explicit rate limit, however, keeps the lower cap for this batch.
			if limited {
				ceiling = limit
			}
			if r.result.warning == "" && len(r.result.rows) == 1 && r.result.rows[0].item.Status == "resolved" {
				healthy++
				if healthy == 8 {
					limit = min(limit+1, ceiling)
					healthy = 0
				}
			} else {
				healthy = 0
			}
			if temporary && pass < len(delays) {
				retry = append(retry, r.job)
				continue
			}
			accept(inspectionUpdate{r.job.number, r.result})
		}
		targets = retry
	}
}
