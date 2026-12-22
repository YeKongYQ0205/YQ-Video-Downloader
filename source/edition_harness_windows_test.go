//go:build windows && uitest

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Seed only the isolated UI profile. The drive mismatch and absent receipt
// exercise the same checks as a real disk change without touching a device.
func seedEpisodes(t *testing.T, p locations, root string, clip []byte) {
	t.Helper()
	const url = biliHome + "video/BV1Qn411X7Q9"
	b := newTask([]string{url})
	b.Root = filepath.Join(root, "本地收藏")
	dir := p.out(b)
	if os.MkdirAll(dir, 0700) != nil || os.MkdirAll(p.stateRoot(), 0700) != nil {
		t.Fatal("fixture folder")
	}
	var all []historyEntry
	for i, title := range []string{"认识光线与构图", "如何选择镜头", "海边日出实拍", "夜景拍摄与长曝光", "人像的自然光"} {
		raw := fmt.Sprintf("%s?p=%d", url, i+1)
		cid := int64(2501 + i)
		details := mediaDetails{Title: title, Author: "山川影像", Page: raw, Alias: "av91002", Platform: "bilibili", Total: 12, CID: cid, Audio: "AAC 128 kbps"}
		name := fmt.Sprintf("%02d - %s.mp4", i+1, title)
		saved := savedOutput{Name: name, Size: int64(len(clip))}
		if i != 2 {
			if err := os.WriteFile(filepath.Join(dir, name), clip, 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			saved, err = outputInfo(dir, name)
			if err != nil {
				t.Fatal(err)
			}
			saved.Hash, err = mediaDigest(t.Context(), dir, saved)
			if err != nil {
				t.Fatal(err)
			}
		}
		saved.Height, saved.Codec = 1080, "H.264"
		if i == 4 {
			saved.Height = 2160
		}
		volume, _ := diskNumber(dir)
		if i == 3 {
			volume ^= 1
		}
		all = append(all, historyEntry{Details: details, CompletedAt: time.Now().Add(-time.Duration(i+1) * time.Hour).UnixMilli(),
			Volume: volume, Key: historyKey(raw, 0, cid), Work: submissionKey(raw), ID: b.ID, Root: b.Root, File: saved})
	}
	if err := p.history().add(all); err != nil {
		t.Fatal(err)
	}
}
