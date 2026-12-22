package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkMediaDigest(b *testing.B) {
	dir := b.TempDir()
	data := make([]byte, 1<<20)
	for i := range data {
		data[i] = byte(i)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample.mp4"), data, 0600); err != nil {
		b.Fatal(err)
	}
	file, err := outputInfo(dir, "sample.mp4")
	if err != nil {
		b.Fatal(err)
	}
	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if got, err := mediaDigest(b.Context(), dir, file); err != nil || got != want {
			b.Fatal("digest mismatch", err)
		}
	}
}

// Use synthetic receipts and the same on-disk format as the desktop client.
func benchmarkHistory(b *testing.B) downloadHistory {
	base := b.TempDir()
	p := locations{root: filepath.Join(base, "Downloads"), work: filepath.Join(base, "DSH-Go", stateDirectory, "active")}
	if err := os.MkdirAll(p.work, 0700); err != nil {
		b.Fatal(err)
	}
	h := p.history()
	rows := make([]historyEntry, maxHistory)
	for i := range rows {
		cid := int64(i + 1)
		rows[i] = historyEntry{
			ID: "20261201-123456-abcd0123", Root: p.root, CompletedAt: int64(maxHistory - i),
			Key: historyKey(statusVideo, 0, cid), Receipt: fmt.Sprintf("%064x", cid),
			Details: mediaDetails{Page: statusVideo, CID: cid, Platform: "bilibili", Author: "小林", Title: "摄影基础"},
			File:    savedOutput{Name: "摄影基础.mp4", Size: 10000, Codec: "H.264", Height: 1080},
		}
	}
	if err := h.add(rows); err != nil {
		b.Fatal(err)
	}
	return h
}

func BenchmarkHistory(b *testing.B) {
	h := benchmarkHistory(b)
	for _, test := range []struct{ name, query string }{{"List", ""}, {"Search", "不存在的作品"}} {
		b.Run(test.name, func(b *testing.B) {
			f := historyFilter{Query: test.query}
			if _, err := h.list(f, 1); err != nil {
				b.Fatal(err)
			}
			for b.Loop() {
				if _, err := h.list(f, 1); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("Duplicates", func(b *testing.B) {
		job := task{URLs: []string{"https://example.org/other"}, Selection: []int{0}}
		for b.Loop() {
			if _, err := h.checkDuplicates(job, []int{1}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Record", func(b *testing.B) {
		rows, err := h.read()
		if err != nil || len(rows) != maxHistory {
			b.Fatal("invalid history", err)
		}
		entry := rows[0]
		for b.Loop() {
			entry.CompletedAt++
			if err := h.add([]historyEntry{entry}); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkSelection(b *testing.B) {
	c := videoCatalog{id: "batch", rows: make([]candidate, maxExpandedLinks)}
	req := request{ID: c.id, Naming: "{序号} - {标题} - {画质}"}
	for i := range c.rows {
		c.rows[i] = candidate{target: videoTarget{url: statusVideo, cid: int64(i + 1)},
			item: itemView{Link: i + 1, Title: "摄影基础", Author: "小林", Source: "bilibili", Height: 1080}}
		req.Selected = append(req.Selected, i+1)
	}
	for b.Loop() {
		if _, ok := c.selection(req); !ok {
			b.Fatal("invalid selection")
		}
	}
}

// Exercise the scheduler and the page actually sent by the command loop.
func BenchmarkQueueProgress(b *testing.B) {
	for _, state := range []string{"Pending", "Paused"} {
		b.Run(state, func(b *testing.B) {
			base := b.TempDir()
			p := locations{root: filepath.Join(base, "Downloads"), work: filepath.Join(base, "DSH-Go", stateDirectory, "active")}
			job := newTask(make([]string, maxExpandedLinks))
			job.Concurrency, job.Expanded = 1, true
			job.Selection, job.Paused = make([]int, len(job.URLs)), make([]bool, len(job.URLs))
			for i := range job.URLs {
				job.URLs[i], job.Paused[i] = "https://example.org/video", i > 0 && state == "Paused"
			}
			ctx, cancel := context.WithCancel(b.Context())
			defer cancel()
			events := make(chan event)
			go runDownloads(ctx, p, job, events, func(ctx context.Context, _ locations, _ task, _ int, v *view, report func(view)) error {
				v.Status = "downloading"
				for ctx.Err() == nil {
					v.Bytes++
					report(*v)
				}
				return ctx.Err()
			})
			manager := batchManager{send: func(v view) {
				if len(v.Items) != maxWaitingItems+1 || v.Waiting != maxExpandedLinks-1 {
					b.Fatal("incomplete page")
				}
			}}
			batch := batchJob{savedBatch: savedBatch{p, job}}
			for b.Loop() {
				e := <-events
				if e.end != nil {
					b.Fatal("unexpected completion", e.state.Message)
				}
				batch.state = e.state
				manager.publish(&batch, "")
			}
			cancel()
			for (<-events).end == nil {
			}
		})
	}
}
