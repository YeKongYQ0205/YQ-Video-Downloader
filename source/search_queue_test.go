package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Use the same length-prefixed pipes as the host. The child never connects to a
// website: .mp4 inputs are immediate and Douyin waits for the test host's reply.
func TestSearchQueueProcess(t *testing.T) {
	root := os.Getenv("YQ_TEST_SEARCH_ROOT")
	if root == "" {
		t.Skip("child process")
	}
	p := locations{root: filepath.Join(root, "output"), work: filepath.Join(root, "DSH-Go", stateDirectory, "active"), bin: root}
	http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodHead || r.URL.Host != "fixtures.invalid" || r.URL.Path != "/second.mp4" {
			t.Errorf("unexpected network request during offline search")
			return nil, io.ErrUnexpectedEOF
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"video/mp4"}}, ContentLength: 123456, Body: http.NoBody}, nil
	})
	session(p, 1, nil)
	os.Stdout = os.Stderr
}

type searchTestEvent struct {
	SelectionSaved                                                                                  bool
	Status, Phase, ID, Reply, Mode, Message, SearchID                                               string
	SearchBusy, SearchFrozen, SearchFailed, Restored                                                bool
	SearchQueued, SearchRunning, SearchSaving, SearchCount, SearchTotal, SearchLimit, Ticket, Total int
	SearchStatus, Revision                                                                          string
	SearchRemove, Count, Serial                                                                     int
	SearchJobs                                                                                      []searchJobView
	SearchRows                                                                                      []searchSummary
	Plan                                                                                            *downloadPlan
	RetryDouyin                                                                                     *douyinQuery
	Items                                                                                           []itemView
}

type searchTestPipe struct {
	t   *testing.T
	in  io.WriteCloser
	out io.Reader
	cmd *exec.Cmd
}

func startSearchTest(t *testing.T, root string) *searchTestPipe {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// t.Context is cancelled before Cleanup. Let the child consume stdin EOF
	// and release its writers before the outer deadline can kill it.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestSearchQueueProcess$")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "YQ_TEST_SEARCH_ROOT="+root)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	p := &searchTestPipe{t, in, out, cmd}
	t.Cleanup(func() { defer cancel(); p.close() })
	if first := p.next(); first.Status != "idle" {
		t.Fatal("engine did not start", first.Status)
	}
	return p
}
func (p *searchTestPipe) close() {
	if p.in == nil {
		return
	}
	p.in.Close()
	p.in = nil
	if err := p.cmd.Wait(); err != nil && !p.t.Failed() {
		p.t.Fatal("engine did not shut down", err)
	}
}
func (p *searchTestPipe) send(v any) {
	p.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		p.t.Fatal(err)
	}
	if err = binary.Write(p.in, binary.LittleEndian, uint32(len(b))); err != nil {
		p.t.Fatal(err)
	}
	if _, err = p.in.Write(b); err != nil {
		p.t.Fatal(err)
	}
}
func (p *searchTestPipe) next() searchTestEvent {
	p.t.Helper()
	var v searchTestEvent
	var n uint32
	if err := binary.Read(p.out, binary.LittleEndian, &n); err != nil || n > maxFrame {
		p.t.Fatal("missing or oversized response", n, err)
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(p.out, data); err != nil {
		p.t.Fatal(err)
	}
	if err := json.Unmarshal(data, &v); err != nil {
		p.t.Fatal(err)
	}
	return v
}
func (p *searchTestPipe) wait(status, reply, phase string) searchTestEvent {
	p.t.Helper()
	for {
		v := p.next()
		if v.Status == "note" || v.Status == "blocked" {
			p.t.Fatal("unexpected error", v.Message)
		}
		if v.Status == status && (reply == "" || reply == v.Reply) && (phase == "" || phase == v.Phase) {
			return v
		}
		if v.Phase == "error" || v.Phase == "failed" {
			p.t.Fatal("unexpected failure", v.Reply, v.Message)
		}
	}
}

func TestSearchQueueExitPersistsPartialAndResumesFIFO(t *testing.T) {
	root := t.TempDir()
	p := startSearchTest(t, root)
	p.send(request{Action: "searchAdd", Ticket: 1, URLs: []string{"https://fixtures.invalid/a.mp4", "https://www.douyin.com/video/986"}, Concurrency: 1})
	a := p.wait("searchQueue", "searchAdd", "accepted")
	if a.ID == "" || !a.SearchBusy || a.Ticket != 1 {
		t.Fatal("invalid acknowledgement", a)
	}
	p.wait("douyin", "", "")
	p.send(request{Action: "searchAdd", Ticket: 2, URLs: []string{"https://fixtures.invalid/never.mp4"}})
	b := p.wait("searchQueue", "searchAdd", "accepted")
	if b.ID == a.ID || b.SearchQueued != 1 || b.SearchRunning != 1 {
		t.Fatal("second job did not wait", b)
	}
	p.send(request{Action: "searchExit", Mode: "freeze", Ticket: 3})
	if v := p.wait("searchQueue", "searchExit", "frozen"); !v.SearchFrozen || v.SearchQueued != 1 {
		t.Fatal("exit did not freeze dispatch", v)
	}
	p.send(request{Action: "searchExit", Mode: "confirm", Ticket: 4})
	for {
		v := p.next()
		for _, j := range v.SearchJobs {
			if j.ID == b.ID && j.Phase != "queued" {
				t.Fatal("queued batch started during exit")
			}
		}
		if v.Reply == "searchExit" && v.Phase == "ready" {
			if v.Ticket != 4 || v.SearchBusy || !v.SearchFrozen || v.SearchCount != 0 {
				t.Fatal("premature exit", v)
			}
			break
		}
		if v.Phase == "failed" || v.Phase == "error" {
			t.Fatal("exit failed", v.Message)
		}
	}
	p.close()
	p = startSearchTest(t, root)
	v := p.wait("searchQueue", "", "restored")
	if !v.SearchBusy || len(v.SearchJobs) != 2 || v.SearchJobs[0].ID != a.ID || v.SearchJobs[0].Completed != 1 || v.SearchJobs[0].Count != 1 || v.SearchJobs[1].ID != b.ID || v.SearchQueued != 1 {
		t.Fatal("restart lost progress or changed order", v)
	}
	bridge := p.wait("douyin", "", "")
	p.send(request{Action: "douyinResult", ID: bridge.ID, Douyin: &douyinResult{State: "unavailable"}})
	if done := p.wait("searchQueue", "", "saved"); done.ID != a.ID || done.Count != 1 {
		t.Fatal("first batch not committed", done)
	}
	if done := p.wait("searchQueue", "", "saved"); done.ID != b.ID || done.SearchBusy {
		t.Fatal("second batch not committed", done)
	}
	p.close()
	p = startSearchTest(t, root)
	p.send(request{Action: "searchList", Page: 1, Ticket: 5})
	list := p.wait("searchQueue", "searchList", "ok")
	if list.SearchBusy || len(list.SearchRows) != 2 || list.SearchRows[1].ID != a.ID || list.SearchRows[0].ID != b.ID {
		t.Fatal("completed search replayed or missing", list)
	}
}

func TestSearchQueueResumeNotifiesUIAndTracksWrites(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	p.send(request{Action: "searchExit", Mode: "freeze", Ticket: 1})
	p.wait("searchQueue", "searchExit", "frozen")
	p.send(request{Action: "searchExit", Mode: "cancel", Ticket: 2})
	p.wait("searchQueue", "searchExit", "resumed")
	// A host consumes searchExit replies. This request is a barrier to prove
	// the web page got its own unfreeze notification, even with an empty queue.
	p.send(request{Action: "searchQueue", Ticket: 3})
	if v := p.next(); v.Phase != "resumed" || v.Reply != "" || v.SearchFrozen || v.SearchBusy {
		t.Fatal("page left frozen after cancelling exit", v)
	}
	p.wait("searchQueue", "searchQueue", "ok")
	for _, req := range []request{{Action: "searchLimit", Limit: 25}, {Action: "searchForget", ID: "missing", Confirmed: true}} {
		p.send(req)
		if v := p.next(); !v.SearchBusy || v.Reply != "" {
			t.Fatal("disk write not protected from maintenance", v)
		}
		if v := p.wait("searchQueue", req.Action, ""); v.SearchBusy {
			t.Fatal("disk write stayed busy", v)
		}
	}
}

func (p *searchTestPipe) add(urls ...string) searchTestEvent {
	p.t.Helper()
	p.send(request{Action: "searchAdd", URLs: urls, Concurrency: 1})
	return p.wait("searchQueue", "searchAdd", "accepted")
}

const blockedURL = "https://www.douyin.com/video/986"

func TestSearchQueueFreezeCancellationAndStopByID(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	a := p.add("https://fixtures.invalid/a.mp4", blockedURL)
	bridge := p.wait("douyin", "", "")
	b := p.add(blockedURL)
	c := p.add("https://fixtures.invalid/c.mp4")
	d := p.add("https://fixtures.invalid/d.mp4")
	p.send(request{Action: "searchStop", ID: d.ID, Mode: "cancel"})
	if v := p.wait("searchQueue", "", "cancelled"); v.ID != d.ID || v.SearchQueued != 2 {
		t.Fatal("removed wrong waiting batch", v)
	}
	p.send(request{Action: "searchExit", Mode: "freeze", Ticket: 10})
	p.wait("searchQueue", "searchExit", "frozen")
	p.send(request{Action: "douyinResult", ID: bridge.ID, Douyin: &douyinResult{State: "unavailable"}})
	if v := p.wait("searchQueue", "", "saved"); v.ID != a.ID || v.Count != 1 || v.SearchStatus != "partial" || !v.SearchFrozen || v.SearchRunning != 0 || v.SearchQueued != 2 {
		t.Fatal("freeze lost a partial result or dispatched a waiter", v)
	}
	p.send(request{Action: "searchExit", Mode: "cancel", Ticket: 11})
	if v := p.wait("searchQueue", "searchExit", "resumed"); v.SearchFrozen || v.SearchRunning != 1 || v.SearchJobs[0].ID != b.ID {
		t.Fatal("FIFO did not resume", v)
	}
	p.wait("douyin", "", "")
	// A stale cancel is not permission to interrupt a scan that already started.
	for _, req := range []request{{Action: "searchStop", ID: b.ID, Mode: "cancel"}, {Action: "searchStop", ID: a.ID, Mode: "stop"}} {
		p.send(req)
		if v := p.wait("searchQueue", "searchStop", "error"); v.SearchJobs[0].ID != b.ID || v.SearchJobs[0].Phase != "searching" {
			t.Fatal("stale stop changed current scan", v)
		}
	}
	p.send(request{Action: "searchStop", ID: b.ID, Mode: "stop"})
	if v := p.wait("searchQueue", "", "cancelled"); v.ID != b.ID || v.SearchJobs[0].ID != c.ID || v.SearchRunning != 1 {
		t.Fatal("stop did not advance", v)
	}
	if v := p.wait("searchQueue", "", "saved"); v.ID != c.ID || v.SearchBusy {
		t.Fatal("unexpected terminal state", v)
	}
	p.send(request{Action: "searchList"})
	if v := p.wait("searchQueue", "searchList", "ok"); len(v.SearchRows) != 2 || v.SearchRows[0].ID != c.ID || v.SearchRows[1].ID != a.ID {
		t.Fatal("unexpected saved jobs", v)
	}
}

func TestSearchQueueExitWriteFailure(t *testing.T) {
	for _, mode := range []string{"retry", "discard", "stay"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			p := startSearchTest(t, root)
			a := p.add("https://fixtures.invalid/one.mp4", blockedURL)
			p.wait("douyin", "", "")
			p.add("https://fixtures.invalid/never.mp4")
			tmp := filepath.Join(root, "DSH-Go", stateDirectory, "search-results", a.ID+".queue.tmp")
			if err := os.MkdirAll(tmp, 0700); err != nil {
				t.Fatal(err)
			}
			p.send(request{Action: "searchExit", Mode: "freeze", Ticket: 1})
			p.wait("searchQueue", "searchExit", "frozen")
			p.send(request{Action: "searchExit", Mode: "confirm", Ticket: 2})
			if v := p.wait("searchQueue", "", "failed"); v.ID != a.ID || !v.SearchBusy || !v.SearchFailed || v.SearchQueued != 1 || v.Count != 1 {
				t.Fatal("failed save discarded a batch", v)
			}
			if v := p.wait("searchQueue", "searchExit", "failed"); v.Ticket != 2 || v.Mode != "confirm" || !v.SearchFrozen || v.SearchSaving != 1 || v.SearchQueued != 1 {
				t.Fatal("failed save incorrectly acknowledged exit", v)
			}
			if err := os.Rename(tmp, tmp+".blocked"); err != nil {
				t.Fatal(err)
			}
			p.send(request{Action: "searchExit", Mode: mode, Ticket: 3})
			if mode == "stay" {
				if v := p.wait("searchQueue", "searchExit", "resumed"); !v.SearchFailed || v.SearchFrozen || !v.SearchBusy {
					t.Fatal("failed result lost on stay", v)
				}
				p.send(request{Action: "searchRetry", Mode: "discard", ID: a.ID})
				p.wait("searchQueue", "searchRetry", "error")
				p.send(request{Action: "searchRetry", ID: a.ID})
				if v := p.wait("searchQueue", "", "resumed"); v.SearchRunning != 1 || v.SearchQueued != 1 || v.SearchJobs[0].Completed != 1 {
					t.Fatal("retry lost original progress", v)
				}
			} else {
				if v := p.wait("searchQueue", "searchExit", "ready"); v.Ticket != 3 || v.Mode != mode || v.SearchBusy {
					t.Fatal("retry did not finish", v)
				}
				p.close()
				p = startSearchTest(t, root)
				p.wait("searchQueue", "", "restored")
			}
			if mode != "discard" {
				bridge := p.wait("douyin", "", "")
				p.send(request{Action: "douyinResult", ID: bridge.ID, Douyin: &douyinResult{State: "unavailable"}})
				if v := p.wait("searchQueue", "", "saved"); v.ID != a.ID || v.Count != 1 {
					t.Fatal("retry lost original results", v)
				}
			}
			if v := p.wait("searchQueue", "", "saved"); v.ID == a.ID || v.SearchBusy {
				t.Fatal("the queued batch was lost", v)
			}
			p.send(request{Action: "searchList"})
			v := p.wait("searchQueue", "searchList", "ok")
			if mode == "discard" && v.SearchTotal != 1 || mode != "discard" && (v.SearchTotal != 2 || v.SearchRows[1].ID != a.ID) {
				t.Fatal("unexpected records after failure", v)
			}
		})
	}
}

func TestSearchQueueReopensOldCatalogDuringSearch(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	original := p.add("https://fixtures.invalid/first.mp4", "https://fixtures.invalid/second.mp4", "https://fixtures.invalid/first.mp4")
	if v := p.wait("searchQueue", "", "saved"); v.Count != 2 || v.ID != original.ID {
		t.Fatal("batch not deduplicated", v)
	}
	active := p.add(blockedURL)
	p.wait("douyin", "", "")
	p.send(request{Action: "searchOpen", ID: original.ID, Ticket: 4})
	if v := p.wait("searchQueue", "searchOpen", "ok"); v.Ticket != 4 || v.SearchRunning != 1 {
		t.Fatal("opening interrupted the queue", v)
	}
	page := p.wait("catalog", "", "searching")
	if !page.Restored || page.SearchID != original.ID || page.ID == original.ID || len(page.Items) != 2 || page.Items[0].Link != 1 || page.Items[1].Link != 2 {
		t.Fatal("wrong restored catalog", page)
	}
	p.wait("catalog", "", "results")
	review := request{Action: "plan", ID: page.ID, Ticket: 5, Selected: []int{2}, Concurrency: 1}
	p.send(review)
	if v := p.wait("plan", "plan", ""); v.Plan == nil || v.Plan.Block == "" {
		t.Fatal("restored row was downloadable without verification", v)
	}
	p.send(request{Action: "resolve", ID: page.ID, Selected: []int{2}, Concurrency: 1})
	if v := p.wait("catalog", "", "resolved"); v.ID != page.ID || !v.Restored || len(v.Items) != 1 || v.Items[0].Link != 2 || v.Items[0].Status != "resolved" || v.Items[0].Size != 123456 {
		t.Fatal("did not verify only the selected row", v)
	}
	p.send(request{Action: "searchStop", ID: active.ID, Mode: "stop"})
	p.wait("searchQueue", "", "cancelled")
	review.Ticket++
	p.send(review)
	if v := p.wait("plan", "plan", ""); v.Plan == nil || v.Plan.Block != "" {
		t.Fatal("foreground plan lost after background stop", v)
	}
	p.send(request{Action: "searchOpen", ID: original.ID, Ticket: 6, Fresh: true})
	p.wait("searchQueue", "searchOpen", "error")
	p.send(request{Action: "searchOpen", ID: original.ID, Ticket: 7, Fresh: true, Confirmed: true})
	p.wait("searchQueue", "searchOpen", "ok")
	if v := p.wait("catalog", "", "results"); v.Restored || v.ID == page.ID {
		t.Fatal("session did not get new catalog ID", v)
	}
}

func TestSearchQueueRapidCompletionAndConfirmedRetention(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	add := func(u string) searchTestEvent {
		p.add("https://fixtures.invalid/" + u + ".mp4")
		return p.wait("searchQueue", "", "saved")
	}
	a, b := add("a"), add("b")
	p.send(request{Action: "searchOpen", ID: a.ID, Fresh: true})
	p.wait("searchQueue", "searchOpen", "ok")
	front := p.wait("catalog", "", "results")
	if front.Restored || front.SearchID != a.ID {
		t.Fatal("next batch stole the previous handoff", front)
	}
	if a.Serial == 0 || b.Serial <= a.Serial {
		t.Fatal("identical titles not distinguishable in session", a, b)
	}
	p.send(request{Action: "searchLimit", Limit: 1})
	v := p.wait("searchQueue", "searchLimit", "confirm")
	if v.SearchRemove != 1 || v.SearchLimit != 20 || v.Revision == "" {
		t.Fatal("missing confirmation", v)
	}
	c := add("c")
	p.send(request{Action: "searchLimit", Limit: 1, Confirmed: true, Revision: v.Revision})
	v = p.wait("searchQueue", "searchLimit", "confirm")
	if v.SearchRemove != 2 || v.SearchTotal != 3 || v.SearchLimit != 20 {
		t.Fatal("stale confirmation removed new rows", v)
	}
	p.send(request{Action: "searchLimit", Limit: 1, Confirmed: true, Revision: v.Revision})
	if v := p.wait("searchQueue", "searchLimit", "ok"); v.SearchLimit != 1 || len(v.SearchRows) != 1 || v.SearchRows[0].ID != c.ID {
		t.Fatal("wrong retention", v)
	}
	p.send(request{Action: "searchOpen", ID: b.ID, Fresh: true, Confirmed: true})
	p.wait("searchQueue", "searchOpen", "error")
	p.send(request{Action: "searchForget", ID: c.ID, Confirmed: true})
	p.wait("searchQueue", "searchForget", "ok")
	p.send(request{Action: "searchOpen", ID: c.ID, Fresh: true, Confirmed: true})
	p.wait("searchQueue", "searchOpen", "error")
	p.send(request{Action: "edit", ID: front.ID})
	p.wait("catalog", "", "closed")
}

func TestSearchForgetClosesOnlyMatchingOpening(t *testing.T) {
	for _, tc := range []struct {
		name, opening, removed string
		close                  bool
	}{
		{"current", "one", "A", true},
		{"failed current", "one", "B", false},
		{"reopened", "two", "A", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			front := videoCatalog{id: "one", searchID: "A", phase: "resolving", cancel: cancel}
			var closed []view
			q := newSearchQueue(t.Context(), locations{}, &front, nil, func(v view) {
				if v.Status == "catalog" {
					closed = append(closed, v)
				}
			}, nil)
			q.ioDone = make(chan searchIOResult)
			req := request{Action: "searchForget", Records: []string{"A", "B"}, Confirmed: true}
			q.handle(req, nil)
			op := q.pending[0]
			q.pending = nil
			front.id = tc.opening
			r := searchReply(req, "ok")
			r.SearchQueueView = &SearchQueueView{SearchRemoved: []string{tc.removed}}
			q.finishIO(searchIOResult{searchIO: op, reply: r}, nil)
			if tc.close {
				if len(closed) != 1 || closed[0].Phase != "closed" || closed[0].ID != "one" || closed[0].SearchID != "A" || front.id != "" || ctx.Err() == nil {
					t.Fatal("deletion did not close the matching list and stop resolution", closed)
				}
			} else if len(closed) != 0 || front.id != tc.opening || ctx.Err() != nil {
				t.Fatal("unrelated or stale deletion closed the list", closed)
			}
		})
	}
}

func TestSearchQueueBoundsFastProgressAndKeepsOrder(t *testing.T) {
	const n = maxExpandedLinks
	var packets, last, count int
	q := newSearchQueue(t.Context(), locations{}, nil, nil, func(v view) {
		packets++
		last = v.SearchJobs[0].Completed
		count = v.SearchJobs[0].Count
	}, nil)
	j := &searchJob{searchJobView: searchJobView{ID: "test-job", Total: n, Phase: "searching"}}
	q.jobs = append(q.jobs, j)
	q.scan.groups = make([]inspection, n)
	for i := n - 1; i >= 0; i-- {
		row := candidate{target: videoTarget{url: "https://fixtures.invalid/a.mp4"}}
		if i == 0 {
			row.target.url = "https://fixtures.invalid/b.mp4"
		}
		q.receive(inspectionUpdate{number: i, result: inspection{rows: []candidate{row}}}, true)
	}
	if packets > n/10 || last != n || count != 2 {
		t.Fatalf("1000 completions produced %d full queue frames, last %d, unique %d", packets, last, count)
	}
	q.scan.finishSearch()
	if len(q.scan.rows) != 2 || q.scan.rows[0].target.url != "https://fixtures.invalid/b.mp4" {
		t.Fatal("lost input order")
	}
}

func TestSearchQueueCoalescesOnlyConsecutiveReads(t *testing.T) {
	// Hold the disk lane busy. Only redundant reads may be collapsed, never
	// a mutation, an opened record, or the request following one of those.
	var replies []view
	q := newSearchQueue(t.Context(), locations{}, nil, nil, func(v view) { replies = append(replies, v) }, nil)
	q.ioDone = make(chan searchIOResult)
	for i := 1; i <= 20; i++ {
		q.handle(request{Action: "searchList", Page: i, Ticket: i}, nil)
	}
	q.handle(request{Action: "searchForget", ID: "one", Confirmed: true, Ticket: 21}, nil)
	q.handle(request{Action: "searchList", Page: 1, Ticket: 22}, nil)
	if len(q.pending) != 3 || q.pending[0].req.Ticket != 20 || q.pending[1].req.Ticket != 21 || q.pending[2].req.Ticket != 22 {
		t.Fatalf("incorrect backlog length or order: %d", len(q.pending))
	}
	for i := range 19 {
		if replies[i].Ticket != i+1 || replies[i].Reply != "searchList" || replies[i].Phase != "superseded" {
			t.Fatal("superseded read did not get an acknowledgement")
		}
	}
}

func TestSearchQueueStopDuringTitleEnrichment(t *testing.T) {
	ctx, stop := context.WithCancelCause(t.Context())
	defer stop(nil)
	prior := http.DefaultTransport
	defer func() { http.DefaultTransport = prior }()
	http.DefaultTransport = dyTestHTTP(func(r *http.Request) (*http.Response, error) {
		stop(errSearchStopped)
		return nil, context.Canceled
	})
	original := inspection{rows: []candidate{{target: videoTarget{url: "https://fixtures.invalid/first.mp4"}}}}
	result := pageLinks(ctx, "https://fixtures.invalid/list", original)
	if !result.partial || len(result.rows) != 1 || result.rows[0].target != original.rows[0].target {
		t.Fatal("stop during title enrichment would drop already validated rows")
	}
}

func TestSearchQueueRetryTargetBelongsToVisibleBatch(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	a := p.add("https://fixtures.invalid/a.mp4", blockedURL)
	bridge := p.wait("douyin", "", "")
	p.send(request{Action: "douyinResult", ID: bridge.ID, Douyin: &douyinResult{State: "verify"}})
	p.wait("searchQueue", "", "saved")
	b := p.add("https://www.douyin.com/video/987")
	p.wait("douyin", "", "")
	p.send(request{Action: "searchOpen", ID: a.ID, Fresh: true})
	v := p.wait("catalog", "", "results")
	if v.RetryDouyin == nil || v.RetryDouyin.ID != "986" || v.RetryDouyin.Kind != "video" || v.RetryDouyin.Download {
		t.Fatal("visible retry would refer to the latest background request", v)
	}
	p.send(request{Action: "searchOpen", ID: a.ID, Confirmed: true})
	if v := p.wait("catalog", "", "results"); !v.Restored || v.RetryDouyin != nil {
		t.Fatal("stale retry target restored", v)
	}
	p.send(request{Action: "searchStop", ID: b.ID, Mode: "stop"})
	p.wait("searchQueue", "", "cancelled")
}

func TestSearchQueueMalformedRetentionDoesNotBreakSession(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	active := p.add(blockedURL)
	p.wait("douyin", "", "")
	p.send(map[string]any{"action": "searchLimit", "limit": "invalid", "ticket": 9})
	if v := p.wait("searchQueue", "searchLimit", "error"); v.Ticket != 9 || v.SearchRunning != 1 || v.SearchJobs[0].ID != active.ID {
		t.Fatal("invalid input changed active queue", v)
	}
	p.send(request{Action: "searchStop", ID: active.ID, Mode: "stop"})
	p.wait("searchQueue", "", "cancelled")
}

func TestSearchQueueDelayedOpenProtectsNewForegroundWork(t *testing.T) {
	for _, state := range []string{"replaced", "resolving"} {
		t.Run(state, func(t *testing.T) {
			var packets []view
			active := videoCatalog{id: "first", phase: "results"}
			q := newSearchQueue(t.Context(), locations{}, &active, nil, func(v view) { packets = append(packets, v) }, nil)
			req := request{Action: "searchOpen", ID: "record", Ticket: 7, Confirmed: true}
			load := searchIOResult{searchIO: searchIO{req: req, frontID: active.id}}
			if state == "replaced" {
				active.id = "second"
			} else {
				active.phase = "resolving"
				active.cancel = func() { t.Error("an old catalog read cancelled a newer resolution") }
			}
			id, phase := active.id, active.phase
			q.finishIO(load, nil)
			if active.id != id || active.phase != phase || len(packets) != 1 || packets[0].Phase != "error" || packets[0].Ticket != 7 {
				t.Fatal("delayed open replaced the active catalog")
			}
		})
	}
}

func TestSearchQueueStopsMidPlaylistBeforeFirstTargetCompletes(t *testing.T) {
	p, _ := parallelFixture(t)
	known := newWorkIndex()
	q := newSearchQueue(t.Context(), p, nil, &known, func(view) {}, nil)
	defer q.close()
	id := newTask(nil).ID
	job := &searchJob{searchJobView: searchJobView{ID: id, Source: "home", Title: "本地列表", Phase: "stopping", Total: 1}}
	q.jobs = []*searchJob{job}
	q.scan.groups = make([]inspection, 1)
	_, q.stop = context.WithCancelCause(t.Context())
	result := inspection{partial: true}
	for _, name := range []string{"first", "second", "first"} {
		target := videoTarget{url: "https://fixtures.invalid/" + name + ".mp4"}
		result.rows = append(result.rows, candidate{target: target, item: fallbackItem(target)})
	}
	q.receive(inspectionUpdate{result: result}, true)
	q.receive(inspectionUpdate{}, false)
	if q.ioDone == nil {
		t.Fatal("nothing saved when the only input stopped")
	}
	q.finishIO(<-q.ioDone, nil)
	got, err := p.loadSearchRecord(id)
	if err != nil || got.Summary.Status != "stopped" || got.Summary.Completed != 0 || got.Summary.Total != 1 || len(got.Rows) != 2 || got.Rows[0].target != result.rows[0].target || got.Rows[1].target != result.rows[1].target {
		t.Fatal("invalid partial playlist", err, got.Summary)
	}
}

func TestSearchQueueExitWaitsForMutationAndReportsLiveCount(t *testing.T) {
	var sent []view
	stops := 0
	q := newSearchQueue(t.Context(), locations{}, nil, nil, func(v view) { sent = append(sent, v) }, func() int { stops++; return 2 })
	q.ioDone = make(chan searchIOResult)
	q.writes = 1
	q.exitCommand(request{Action: "searchExit", Mode: "freeze", Ticket: 1})
	q.exitCommand(request{Action: "searchExit", Mode: "confirm", Ticket: 2})
	if stops != 0 || q.ready || sent[len(sent)-1].Phase != "saving" {
		t.Fatal("ready before accepted write completed")
	}
	req := request{Action: "searchForget", ID: "record"}
	q.finishIO(searchIOResult{searchIO: searchIO{req: req}, reply: searchReply(req, "ok")}, nil)
	v := sent[len(sent)-1]
	if stops != 1 || !q.ready || v.Status != "searchQueue" || v.Reply != "searchExit" || v.Action != "searchExit" || v.Mode != "confirm" || v.Ticket != 2 || v.Phase != "ready" || v.Running != 2 || v.SearchBusy {
		t.Fatal("invalid live shutdown acknowledgement", v)
	}
}
