package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestReconnectingAppearsInCatalogAndSpaceWithoutMaskingAnActiveTransfer(t *testing.T) {
	job := newTask([]string{"https://fixtures.invalid/one.mp4"})
	job.Selection = []int{0}
	status := view{Link: 1, Status: "reconnecting"}
	m := batchManager{jobs: map[string]*batchJob{"one": {savedBatch: savedBatch{task: job}, state: snapshot(view{}, nil, []view{status})}}}
	active := m.activeMedia("")
	key := job.historyKey(0)
	if active[key] != "reconnecting" {
		t.Fatalf("wrong network badge: %s", active[key])
	}
	active.put(key, "paused")
	if active[key] != "reconnecting" {
		t.Fatal("inactive item masked waiting network")
	}
	active.put(key, "downloading")
	active.put(key, "reconnecting")
	if active[key] != "downloading" {
		t.Fatal("actual transfer takes precedence")
	}
}

func TestAutomaticRecoveryReleasesSlotAndPreservesOtherItems(t *testing.T) {
	p, b := parallelFixture(t)
	b.pool = newSlots(1)
	b.Paused = []bool{false, false, true, false}
	synctest.Test(t, func(t *testing.T) {
		var order []int
		started := time.Now()
		b.controls = make(chan itemControl, 1)
		events := make(chan event, 8)
		go runDownloads(t.Context(), p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
			order = append(order, i)
			if i == 0 && len(order) < 7 {
				v.Message, _ = downloadFailure("ERROR: getaddrinfo failed", "")
				v.Status, v.Bytes, v.Size = "downloading", 8192, 32768
				return errDisconnected
			}
			if i == 3 {
				v.Message = "登录失效"
				return errors.New("denied")
			}
			return fakeSave(p, b, i)
		})
		var observed bool
		for ev := range events {
			for _, item := range ev.state.Items {
				if item.Status == "reconnecting" {
					observed = true
					if item.Link != 1 || item.Bytes != 8192 || item.Speed != 0 || item.ETA != 0 || item.Message == "" || ev.state.ETA != 0 {
						t.Fatalf("waiting state: %+v", item)
					}
				}
			}
			if ev.end == nil {
				continue
			}
			if !observed || ev.ok || !slices.Equal(order, []int{0, 1, 3, 0, 0, 0, 0}) || !slices.Equal(ev.end.Finished, []bool{true, true, false, false}) || ev.end.failure(3) == "" || ev.end.failure(0) != "" || !ev.end.Paused[2] {
				t.Fatalf("queue order=%v, finished=%v, failures=%v", order, ev.end.Finished, ev.end.Failures)
			}
			if elapsed := time.Since(started); elapsed != 56*time.Second {
				t.Fatalf("delays before recovery: %v", elapsed)
			}
			break
		}
	})
}

func TestReconnectingCanPauseRemoveOrClose(t *testing.T) {
	for _, action := range []string{"pause", "remove", "close"} {
		t.Run(action, func(t *testing.T) {
			p, b := parallelFixture(t)
			b.Paused = []bool{false, true, true, true}
			b.pool = newSlots(1)
			b.controls = make(chan itemControl, 1)
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				calls := 0
				events := make(chan event, 16)
				go runDownloads(ctx, p, b, events, func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
					calls++
					v.Message = "网络中断"
					if calls > 1 {
						return errors.New("unexpected retry")
					}
					return errDisconnected
				})
				start := time.Now()
				sent := false
				for ev := range events {
					if ev.state.Status == "reconnecting" && !sent {
						sent = true
						if action == "close" {
							cancel()
						} else {
							b.controls <- itemControl{Link: 1, Pause: action == "pause", Remove: action == "remove"}
						}
					}
					if ev.end != nil {
						if !sent || calls != 1 || ev.end.failure(0) != "" || time.Since(start) > time.Second || action == "pause" && !ev.end.Paused[0] || action == "remove" && !ev.end.removed(0) {
							t.Fatalf("wait did not respect %s, calls=%d sent=%v", action, calls, sent)
						}
						break
					}
				}
			})
		})
	}
}

func TestAutomaticRecoveryClassifiesOnlyConnectionFailures(t *testing.T) {
	for _, s := range []string{"connection reset by peer", "failed to resolve host", "remote end closed connection", "getaddrinfo failed", "Connection timed out", "IncompleteRead(404 bytes read, 300 more expected)", "[WinError 10054] disconnected"} {
		if _, err := downloadFailure("ERROR: "+s, ""); !errors.Is(err, errDisconnected) {
			t.Errorf("transport: %q: %v", s, err)
		}
	}
	for _, s := range []string{"disk full", "HTTP Error 503: service unavailable", "network error: HTTP Error 429", "captcha after timeout", "not found", "HTTP Error 404", "permission denied", "broken input at https://host/connection?token=private", "unsupported url", "DRM", "requested format is not available", "HTTP Error 401", "HTTP Error 403: connection refused", "bad credentials", "HTTP Error 410: connection reset"} {
		if msg, err := downloadFailure("ERROR: "+s, ""); errors.Is(err, errDisconnected) || strings.Contains(msg, "private") {
			t.Errorf("non-connection failure entered auto recovery: %q", s)
		}
	}
}

func TestAutomaticRecoveryResumesDouyinAtConfirmedOffset(t *testing.T) {
	p, _ := parallelFixture(t)
	p.bin = os.Getenv("VB_BIN")
	clip := fastStartFixture(t, "320x180")
	b := newTask([]string{dyPage})
	b.Selection, b.Expanded, b.Concurrency, b.pool = []int{0}, true, 1, newSlots(1)
	calls := 0
	offset := len(clip) / 2
	rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			res := dyHTTPBody(200, clip[:offset])
			res.ContentLength = int64(len(clip))
			return res, nil
		}
		if req.Header.Get("Range") != fmt.Sprintf("bytes=%d-", offset) {
			t.Errorf("wrong range: %s", req.Header.Get("Range"))
		}
		res := dyHTTPBody(206, clip[offset:])
		res.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", offset, len(clip)-1, len(clip)))
		return res, nil
	})
	fetch := func(ctx context.Context, p locations, b task, i int, v *view, report func(view)) error {
		web := dySession(ctx, func(_ context.Context, q douyinQuery) douyinResult {
			track := douyinTrack{Width: 320, Height: 180, Size: int64(len(clip)), URLs: []string{dyFile}, Codec: "unknown"}
			return douyinResult{ID: q.ID, Title: "续传样片", Duration: 2000, State: "ok", Tracks: []douyinTrack{track}}
		})
		return douyinAttempt(web, p, b, i, v, report, rt)
	}
	events := make(chan event, 16)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	go runDownloads(ctx, p, b, events, fetch)
	observed := false
	for ev := range events {
		if ev.state.Status == "reconnecting" {
			observed = true
		}
		if ev.end != nil {
			if !observed || !ev.ok || calls != 2 || p.verifiedCount(b, 0) != 1 {
				t.Fatalf("wait=%v ok=%v calls=%d %s", observed, ev.ok, calls, ev.state.Message)
			}
			break
		}
	}
}

func TestDisconnectedAttachmentAutomaticallyRepairsMissingFile(t *testing.T) {
	p, b, f := newAttachmentFixture(t, false)
	f.interrupt.Store(true)
	b.pool = newSlots(3)
	ev := runBatchTest(t, p, b, attempt)
	if !ev.ok || f.video.Load() != 1 || f.cover.Load() != 1 || f.sub.Load() != 2 || p.completeCount(b, 0) != 1 {
		t.Fatalf("recovery duplicated or lost output, media=%d cover=%d sub=%d, %s", f.video.Load(), f.cover.Load(), f.sub.Load(), ev.state.Message)
	}
}

func TestBridgeInterruptionsDoNotRetryAccessFailures(t *testing.T) {
	for _, issue := range []resolveIssue{issueNetwork, issueTimeout, issueLimited, issueLogin, issueMissing, issueDenied, issueServer} {
		ctx, watch := watchConnection(t.Context())
		ctx = usingBili(ctx, func(context.Context, biliQuery) biliResult { return biliResult{Access: "error", Issue: issue} })
		b := newTask([]string{ep34489})
		_, msg := biliDownloads(ctx, locations{}, b, 0)
		if msg == "" || watch.lost() != (issue == issueNetwork || issue == issueTimeout) {
			t.Errorf("issue %s, observed %t", string(issue), watch.lost())
		}
	}
}

func TestTruncatedAndInvalidImagesAreDifferent(t *testing.T) {
	for _, cut := range []bool{false, true} {
		ctx, watch := watchConnection(t.Context())
		body := []byte("not an image format")
		rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
			res := dyHTTPBody(200, body)
			if cut {
				res.ContentLength = 512
				res.Body = io.NopCloser(io.MultiReader(bytes.NewReader(body), errorReader{}))
			}
			return res, nil
		})
		s := attachmentSource{site: "douyin"}
		s.read(ctx, &http.Client{Transport: rt}, "https://a.douyinpic.com/cover.png", 1024)
		if watch.lost() != cut {
			t.Errorf("truncated=%v lost=%v", cut, watch.lost())
		}
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
