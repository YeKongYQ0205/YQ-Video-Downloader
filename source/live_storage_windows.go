package main

import (
	"context"
	"fmt"
	"os"
	"time"
)

// Remember the exact failure when either identity check inside seal fails.
// A later check could see a free probe slot and lose the reason for retrying.
func (s *liveCapture) verifyLiveDestination() bool {
	if s.job.Destination == "" {
		return true
	}
	s.state.Issue = storageReason(liveProbe.checkDestination(s.paths, s.job))
	return s.state.Issue == ""
}

func (s *liveCapture) storageStatus() string {
	if s.job.Destination == "" {
		return ""
	}
	if err := liveProbe.checkDestination(s.paths, s.job); err != nil {
		return storageReason(err)
	}
	disk, err := liveProbe.readSpace(s.state.Folder, false)
	if err != nil {
		return storageReason(err)
	}
	if disk.free < 1<<20 {
		return "output-full"
	}
	return ""
}

// The previous muxer has exited before this runs. Keep undecodable parts
// as evidence and always advance the segment number past them. Returning
// true only permits a fresh room/session lookup, never reuse of a stream.
func (s *liveCapture) resumeStorage(ctx context.Context) bool {
	for round := 0; ctx.Err() == nil && (s.until.IsZero() || s.remaining() > 0); round++ {
		cause := s.storageStatus()
		s.state.Issue = cause
		if cause == "" {
			s.warning = " 存储曾中断，期间可能缺失画面，已保留原有分段。"
			for ctx.Err() == nil {
				info, err := os.Lstat(s.partPath(s.parts + 1))
				if os.IsNotExist(err) {
					return s.until.IsZero() || s.remaining() > 0
				}
				if err != nil || !info.Mode().IsRegular() || storageLink(info) {
					return false
				}
				s.parts++
				if msg := s.seal(ctx, s.partPath(s.parts)); msg != "" && msg != liveCheckFailure && msg != liveTailFailure {
					return false
				}
			}
			return false
		}
		if !transientStorage(cause) || round >= 5 {
			return false
		}
		secs := [...]int{3, 8, 15, 30, 60}[round]
		s.publish("reconnecting", fmt.Sprintf("%s 录制可能有缺口，%d 秒后复核原位置。", storageAdvice(cause), secs))
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Duration(secs) * time.Second):
		}
	}
	return false
}
