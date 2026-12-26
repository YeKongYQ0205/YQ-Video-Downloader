package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// Use the bundled extractor on ordinary webpages. Only the temporarily
// unavailable page should be requested a second time.
func TestWebsiteResolutionRetriesOnlyTemporaryFailure(t *testing.T) {
	bin := os.Getenv("VB_BIN")
	if bin == "" {
		t.Skip("set VB_BIN to run local website resolution")
	}
	t.Setenv("NO_PROXY", "*")
	var mu sync.Mutex
	hits := map[string]int{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".mp4") {
			if r.Method != http.MethodHead {
				t.Error("unexpected media download")
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", "12345")
			return
		}
		mu.Lock()
		hits[r.URL.Path]++
		n := hits[r.URL.Path]
		mu.Unlock()
		switch r.URL.Path {
		case "/flaky":
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		case "/ok":
		case "/private":
			w.WriteHeader(http.StatusForbidden)
			return
		case "/limited":
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, "<html><head><title>Test</title></head><body><video controls src='%s.mp4'></video></body></html>", r.URL.Path)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
	defer cancel()
	c := videoCatalog{id: "website", phase: "results"}
	defer c.close()
	for i, path := range []string{"/ok", "/private", "/flaky", "/limited"} {
		target := videoTarget{url: server.URL + path + "?key=fixture-private"}
		c.rows = append(c.rows, candidate{target: target, item: itemView{Link: i + 1, Status: "pending"}})
	}
	req := request{ID: c.id, Action: "resolve", Selected: []int{1, 2, 3, 4}, Concurrency: 3, Quality: "best"}
	var progress, retried int
	send := func(v view) {
		if v.Attempt == 2 {
			retried++
		}
		if len(v.Items) > 0 {
			progress++
			if v.Completed != progress || v.Total != 4 {
				t.Fatal("duplicate completion", v.Completed, v.Total)
			}
		}
	}
	c.handle(ctx, locations{bin: bin}, req, send, func(msg string) { t.Fatal(msg) })
	for c.updates != nil {
		select {
		case u := <-c.updates:
			c.receive(u, send)
		case <-ctx.Done():
			t.Fatal("resolution stalled")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if c.phase != "resolved" || progress != 4 || retried == 0 || hits["/ok"] != 1 || hits["/private"] != 1 || hits["/flaky"] != 2 || hits["/limited"] != 1 {
		t.Errorf("phase=%s completed=%d retry frames=%d requests=%v", c.phase, progress, retried, hits)
	}
	for i, want := range []string{"", "权限", "", "频繁"} {
		row := c.rows[i].item
		if want == "" {
			if row.Status != "resolved" || row.Size != 12345 {
				t.Errorf("row %d %s, size %d: %s", i, row.Status, row.Size, row.Message)
			}
		} else if row.Status != "error" || !strings.Contains(row.Message, want) || strings.Contains(row.Message, "fixture-private") {
			t.Errorf("row %d missing safe %s error", i, want)
		}
	}
}

func TestResolutionBackoffAndExhaustion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var times []time.Duration
		ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult {
			times = append(times, time.Since(start))
			return douyinResult{State: "network"}
		})
		c := videoCatalog{id: "one", phase: "results", rows: []candidate{{target: videoTarget{url: dyPage}, item: itemView{Link: 1, Status: "pending"}}}}
		defer c.close()
		var frames []view
		send := func(v view) { frames = append(frames, v) }
		c.handle(ctx, locations{}, request{ID: c.id, Action: "resolve", Concurrency: 1, Selected: []int{1}}, send, func(msg string) { t.Fatal(msg) })
		for c.updates != nil {
			c.receive(<-c.updates, send)
		}
		if !slices.Equal(times, []time.Duration{0, time.Second, 4 * time.Second, 9 * time.Second}) {
			t.Fatalf("attempts at %v", times)
		}
		for i, v := range frames[:len(frames)-1] {
			if v.Completed != 0 || v.Phase != "resolving" || len(v.Items) != 0 || v.Attempt != i+1 {
				t.Fatalf("premature progress at frame %d", i)
			}
		}
		final := frames[len(frames)-1]
		if len(frames) != 5 || final.Phase != "resolved" || final.Completed != 1 || len(final.Items) != 1 ||
			final.Items[0].Status != "error" || final.Items[0].Attempt != 4 || !strings.Contains(final.Items[0].Message, "网络") {
			t.Fatalf("expected a single final failure: %+v", final)
		}
	})
}

func TestResolutionCancelDuringBackoffReleasesBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		pool := newSlots(1)
		ctx, cancel := context.WithCancel(context.WithValue(t.Context(), probeBudgetKey{}, pool))
		defer cancel()
		calls := 0
		ctx = dySession(ctx, func(context.Context, douyinQuery) douyinResult {
			calls++
			return douyinResult{State: "network"}
		})
		done := make(chan struct{})
		finished := 0
		go func() {
			defer close(done)
			inspectTargets(ctx, locations{}, "test", []inspectionTarget{{number: 4, target: videoTarget{url: dyPage}}}, 1, false, "best", func(u inspectionUpdate) {
				if u.number == 4 {
					finished++
				}
			})
		}()
		synctest.Wait()
		if pool.used != 0 || len(pool.queue) != 0 || calls != 1 || finished != 0 {
			t.Fatalf("backoff held a slot or finalized the row: used=%d calls=%d finished=%d", pool.used, calls, finished)
		}
		free := pool.reserve("background")
		<-free.ready
		defer free.release()
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("stop did not interrupt the wait")
		}
		time.Sleep(time.Minute)
		if calls != 1 || finished != 0 {
			t.Fatal("cancelled resolution came back")
		}
	})
}

func TestResolutionAdaptsWithinBatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var jobs []inspectionTarget
		for i := 0; i < 14; i++ {
			jobs = append(jobs, inspectionTarget{number: i, target: videoTarget{url: fmt.Sprintf("%s%d", douyinBase, 90001+i)}})
		}
		start := time.Now()
		var mu sync.Mutex
		var started []time.Duration
		calls := map[string]int{}
		ctx := dySession(t.Context(), func(_ context.Context, q douyinQuery) douyinResult {
			mu.Lock()
			calls[q.ID]++
			n := calls[q.ID]
			started = append(started, time.Since(start))
			mu.Unlock()
			time.Sleep(time.Second)
			if q.ID < "90005" && n == 1 {
				return douyinResult{State: "network"}
			}
			r := dySample()
			r.ID = q.ID
			return r
		})
		var complete atomic.Int32
		inspectTargets(ctx, locations{}, "test", jobs, 4, false, "best", func(u inspectionUpdate) {
			if len(u.result.rows) == 1 && u.result.rows[0].item.Status == "resolved" {
				complete.Add(1)
			}
		})
		var first, middle int
		for _, at := range started {
			if at == 0 {
				first++
			}
			if at == 2*time.Second {
				middle++
			}
		}
		if first != 4 || middle > 2 || middle < 1 || len(started) != 18 || complete.Load() != 14 {
			t.Fatalf("expected initial 4, reduced concurrency and four repairs, starts=%v completed=%d", started, complete.Load())
		}
		for _, n := range calls {
			if n > 2 {
				t.Fatal("a recovered row was requeued")
			}
		}
	})
}

func TestResolutionRefreshesFailedBiliDirectory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := http.DefaultTransport
		defer func() { http.DefaultTransport = old }()
		var requests, played, completed atomic.Int32
		http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
			if requests.Add(1) == 1 {
				resp := liveResponse("")
				resp.StatusCode = 503
				return resp, nil
			}
			return (biliFixtureTransport{old}).RoundTrip(r)
		})
		answer := sampleBili(t)
		ctx := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
			played.Add(1)
			return answer
		})
		start := time.Now()
		inspectTargets(ctx, locations{}, "parts", []inspectionTarget{
			{number: 2, target: videoTarget{url: biliHome + "video/BV1Qn411X7Q9", cid: 2501}},
			{number: 6, target: videoTarget{url: biliHome + "video/BV1Qn411X7Q9", cid: 2502}},
		}, 1, false, "best", func(u inspectionUpdate) {
			if len(u.result.rows) == 1 {
				completed.Add(1)
			}
		})
		if time.Since(start) != time.Second || requests.Load() != 2 || played.Load() != 2 || completed.Load() != 2 {
			t.Fatalf("elapsed=%s requests=%d plays=%d resolved=%d", time.Since(start), requests.Load(), played.Load(), completed.Load())
		}
	})
}

func TestResolutionRecoversConcurrencyOnHealthyTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var jobs []inspectionTarget
		for i := range 60 {
			jobs = append(jobs, inspectionTarget{number: i, target: videoTarget{index: i}})
		}
		var active, peak atomic.Int32
		var finished int
		probe := func(_ context.Context, target videoTarget) inspection {
			n := active.Add(1)
			defer active.Add(-1)
			if target.index > 42 {
				for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
				}
			}
			time.Sleep(time.Second)
			if target.index < 4 {
				return inspection{warning: issueNetwork.Error(), issue: issueNetwork}
			}
			return inspection{rows: []candidate{{item: itemView{Status: "resolved"}}}}
		}
		resolveTargets(t.Context(), jobs, 4, probe, func(u inspectionUpdate) {
			if u.number >= 0 {
				finished++
			}
		})
		if peak.Load() != 4 || finished != 60 {
			t.Fatalf("healthy tail concurrency=%d completed=%d", peak.Load(), finished)
		}
	})
}

func TestWebsiteFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		line string
		want resolveIssue
	}{
		{"HTTP Error 502: Bad Gateway", issueServer},
		{"HTTP Error 408: Request Timeout", issueTimeout},
		{"HTTP Error 503: Service Unavailable (Retry-After: 60)", issueLater},
		{"HTTP Error 403: network authentication", issueDenied},
		{"HTTP Error 429: Too Many Requests", issueLimited},
		{"HTTP Error 401: Unauthorized", issueLogin},
		{"HTTP Error 410: Gone", issueMissing},
		{"Private video. Please log in", issueLogin},
		{"This video is DRM protected", issueProtected},
		{"[WinError 10054] connection reset by peer", issueNetwork},
		{"[Errno 11001] getaddrinfo failed", issueNetwork},
		{"The read operation timed out", issueTimeout},
		{"IncompleteRead(42 bytes read, 10 more expected)", issueNetwork},
		{"RemoteDisconnected: Remote end closed connection without response", issueNetwork},
		{"Unable to download webpage: TLS certificate verify failed", ""},
		{"Unsupported URL: https://example.invalid/timeout", ""},
		{"Unexpected failure for episode 503", ""},
		{"Unknown error, see https://example.invalid/watch?timeout=12", ""},
		{"The video is unavailable in your country", ""},
		{"Requested format is not available", ""},
		{"HTTP Error 400: Bad Request, connection closed", ""},
		{"Unable to connect to proxy", "network"},
		{"Temporary failure in name resolution", "network"},
	} {
		msg, issue := websiteFailure("ERROR: [generic] movie: "+tc.line+" (fixture-private)", resolveWarning)
		if issue != tc.want || msg == "" || strings.Contains(msg, "fixture-private") || strings.Contains(msg, "example.invalid") {
			t.Errorf("%s: got %q want %q", tc.line, string(issue), string(tc.want))
		}
	}
}

func TestResolutionHonorsDirectRateLimits(t *testing.T) {
	for _, status := range []int{429, 503} {
		var hits atomic.Int32
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(status)
		}))
		// No extractor is installed here. A rate-limit on the direct file
		// must never be followed by an immediate GET or fallback process.
		result := inspect(t.Context(), locations{bin: t.TempDir()}, videoTarget{url: s.URL + "/movie.mp4"}, false, "best")
		s.Close()
		if hits.Load() != 1 || result.issue.temporary() || (result.issue != issueLimited && result.issue != issueLater) {
			t.Errorf("status %d did not end the attempt safely: %s", status, result.warning)
		}
	}
}

func TestResolutionStopsAfterAccessDecision(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, state := range []string{"verify", "unavailable", "changed", "denied", "permission", "preview", "protected", "error"} {
			start := time.Now()
			calls := 0
			ctx := dySession(t.Context(), func(context.Context, douyinQuery) douyinResult {
				calls++
				if calls == 1 {
					return douyinResult{State: "timeout"}
				}
				return douyinResult{State: state}
			})
			var final inspection
			inspectTargets(ctx, locations{}, "catalog", []inspectionTarget{{number: 2, target: videoTarget{url: dyPage}}}, 1, false, "best", func(u inspectionUpdate) {
				if u.number == 2 {
					final = u.result
				}
			})
			if calls != 2 || time.Since(start) != time.Second || final.issue.temporary() || final.warning == "" {
				t.Errorf("state %s calls=%d warning=%s", state, calls, final.warning)
			}
		}
	})
}

func TestResolutionRetryKeepsPlayerAndChecksRestoredIdentity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const page = "https://example.invalid/show"
		var jobs []inspectionTarget
		c := videoCatalog{phase: "resolving", restored: true, id: "saved", attempt: 1, total: 3}
		for i := range 3 {
			target := videoTarget{url: page, index: i + 1}
			c.rows = append(c.rows, candidate{target: target, item: itemView{Link: i + 1, Status: "pending", sourceID: searchIdentity{Work: "original"}}})
			jobs = append(jobs, inspectionTarget{i, target})
		}
		var order []int
		probe := func(ctx context.Context, target videoTarget) inspection {
			i := target.index
			order = append(order, i)
			if len(order) <= 3 && i != 2 {
				return inspection{issue: issueTimeout, warning: issueTimeout.Error()}
			}
			item := itemView{Status: "resolved", sourceID: searchIdentity{Work: "original"}}
			if i == 3 {
				item.sourceID.Work = "replaced"
			}
			return inspection{rows: []candidate{{target: target, item: item}}}
		}
		var links []int
		resolveTargets(t.Context(), jobs, 1, probe, func(u inspectionUpdate) {
			c.receive(u, func(v view) {
				for _, row := range v.Items {
					links = append(links, row.Link)
				}
			})
		})
		if !slices.Equal(order, []int{1, 2, 3, 1, 3}) || !slices.Equal(links, []int{2, 1, 3}) || c.phase != "resolved" ||
			c.rows[0].item.Status != "resolved" || c.rows[1].item.Attempt > 1 || c.rows[2].item.Status != "error" ||
			!strings.Contains(c.rows[2].item.Message, "变化") {
			t.Fatalf("wrong row, repeat or identity check: requests=%v rows=%v", order, links)
		}
	})
}

func TestStandaloneExtractorKeepsOwnRetry(t *testing.T) {
	args := probeArgs(t.Context(), "fields", false)
	for _, key := range []string{"--extractor-retries", "--retries"} {
		if n := slices.Index(args, key); n < 0 || n+1 == len(args) || args[n+1] != "1" {
			t.Fatalf("standalone attachment lookup lost %s", key)
		}
	}
}

func TestBiliResolutionTransientAndTerminalReplies(t *testing.T) {
	for _, tc := range []struct {
		issue    resolveIssue
		attempts int
	}{
		{issueTimeout, 2}, {issueNetwork, 2}, {issueServer, 2},
		{issueDenied, 1}, {issueLimited, 1}, {issueLogin, 1}, {issueLater, 1}, {issueMissing, 1}, {"", 1}, {"fixture-private", 1},
	} {
		synctest.Test(t, func(t *testing.T) {
			answer := sampleBili(t)
			var calls, completed int
			ctx := usingBili(t.Context(), func(_ context.Context, q biliQuery) biliResult {
				calls++
				if q.Download || q.Ep != 34489 {
					t.Error("wrong episode request")
				}
				if calls == 1 {
					return biliResult{Access: "error", Issue: tc.issue}
				}
				return answer
			})
			var result inspection
			inspectTargets(ctx, locations{}, "episode", []inspectionTarget{{number: 7, target: videoTarget{url: ep34489}}}, 2, false, "720", func(u inspectionUpdate) {
				if u.number == 7 {
					completed++
					result = u.result
				}
			})
			resolved := len(result.rows) == 1 && result.rows[0].item.Status == "resolved" && result.rows[0].item.Height == 720
			if calls != tc.attempts || completed != 1 || resolved != (tc.attempts == 2) || (!resolved && result.warning == "") || strings.Contains(result.warning, "fixture-private") {
				t.Errorf("issue %s: %d attempts, %d final rows, resolved=%v", string(tc.issue), calls, completed, resolved)
			}
		})
	}
}

func TestBiliResolutionHonorsServerWait(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	for _, tc := range []struct {
		status int
		body   string
		want   resolveIssue
	}{{503, "", issueLater}, {429, "", issueLimited}, {403, "", issueDenied}, {200, `{"code":-412}`, issueLimited}, {200, `{"code":-101}`, issueLogin}} {
		var hits atomic.Int32
		http.DefaultTransport = dyTestHTTP(func(*http.Request) (*http.Response, error) {
			hits.Add(1)
			resp := liveResponse(tc.body)
			resp.StatusCode = tc.status
			resp.Header.Set("Retry-After", "120")
			return resp, nil
		})
		var result inspection
		inspectTargets(t.Context(), locations{}, "public", []inspectionTarget{{number: 1, target: videoTarget{url: ep34489}}}, 1, false, "best", func(u inspectionUpdate) { result = u.result })
		if hits.Load() != 1 || result.issue != tc.want || result.warning == "" {
			t.Errorf("status %d: attempts=%d, result=%s", tc.status, hits.Load(), result.warning)
		}
	}
}
