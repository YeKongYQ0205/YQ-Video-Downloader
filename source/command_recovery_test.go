package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"
)

// Only the offending command should fail. Exercise real engine pipes while
// a pending browser request holds a search open, then stop it normally.
func TestMalformedCommandLeavesOtherWorkRunning(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	active := p.add(blockedURL)
	p.wait("douyin", "", "")
	for _, tc := range []struct{ action, status string }{
		{"startSelected", "note"}, {"resumeItem", "note"}, {"cancel", "note"},
		{"historyForget", "historyResult"}, {"liveStart", "liveBatch"}, {"followStart", "followBatch"},
		{"liveChoose", "liveFolder"}, {"followChoose", "followFolder"},
	} {
		p.send(map[string]any{"action": tc.action, "id": "123", "ticket": 42, "confirmed": true, "link": "invalid"})
		v := p.next()
		if v.Status != tc.status || v.ID != "123" || v.Ticket != 42 || v.Message == "" || v.Reply != tc.action {
			t.Fatalf("missing rejection for %s: %+v", tc.action, v)
		}
	}
	p.send(request{Action: "searchQueue", Ticket: 43})
	if v := p.next(); v.Ticket != 43 || v.SearchRunning != 1 || len(v.SearchJobs) != 1 || v.SearchJobs[0].ID != active.ID {
		t.Fatal("invalid commands changed background work", v)
	}
	p.send(request{Action: "searchStop", ID: active.ID, Mode: "stop"})
	p.wait("searchQueue", "", "cancelled")
}

type incompleteFrameWriter struct{}

func (incompleteFrameWriter) Write(data []byte) (int, error) { return len(data) - 1, nil }

func TestIncompleteReplyReportsShortWrite(t *testing.T) {
	if err := writeMessage(incompleteFrameWriter{}, view{Status: "done"}); err != io.ErrShortWrite {
		t.Fatal("an incomplete reply was not reported", err)
	}
}

func TestLargeHistoryDoesNotDisconnectDesktop(t *testing.T) {
	// The platform filter spans all records, even though rows are paged.
	// Each individual value fits the old metadata limit.
	h := &historyPage{Platforms: make([]string, maxHistory)}
	for i := range h.Platforms {
		h.Platforms[i] = strings.Repeat("a", 450) + strconv.Itoa(i)
	}
	var data bytes.Buffer
	for _, v := range []view{
		{Status: "historyResult", Reply: "historyList", Ticket: 7, History: h},
		{Status: "done", Completed: 1},
	} {
		if err := writeMessage(&data, v); err != nil {
			t.Fatal(err)
		}
	}
	next := func() view {
		t.Helper()
		var size uint32
		if binary.Read(&data, binary.LittleEndian, &size) != nil || size == 0 || size > 2<<20 {
			t.Fatalf("the desktop reader would close on a %d-byte frame", size)
		}
		var v view
		if err := json.Unmarshal(data.Next(int(size)), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := next(); v.Status != "historyResult" || v.Reply != "historyList" || v.Ticket != 7 || v.Message == "" || v.History != nil {
		t.Fatal("missing history error acknowledgement")
	}
	if v := next(); v.Status != "done" || v.Completed != 1 || data.Len() != 0 {
		t.Fatal("lost the following transfer notification")
	}
}

func TestCompleteInvalidFrameCanBeSkipped(t *testing.T) {
	p := startSearchTest(t, t.TempDir())
	broken := []byte("{")
	if err := binary.Write(p.in, binary.LittleEndian, uint32(len(broken))); err != nil {
		t.Fatal(err)
	}
	if _, err := p.in.Write(broken); err != nil {
		t.Fatal(err)
	}
	if v := p.next(); v.Status != "note" || v.Message == "" {
		t.Fatal("invalid JSON was not rejected", v.Status)
	}
	p.send(request{Action: "searchQueue", Ticket: 44})
	if v := p.next(); v.Ticket != 44 || v.Status != "searchQueue" || v.Phase != "ok" {
		t.Fatal("lost synchronization after a bad frame")
	}
}
