package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Keep frequent selection writes small and separate from the immutable cards.
// The record digest binds each ordinal to one particular ordered set of works.
// Only fingerprints of explicit choices cross a restart, never selectors or URLs.
const maxPickBytes = 256 << 10

var (
	errPickSave  = errors.New("选片未保存，请检查检索记录是否仍在，以及数据目录能否写入。")
	errPickStale = errors.New("列表或可选规格已变化，请重新选择。")
	errPickRead  = errors.New("上次选片无法核对，已保留检索结果，请重新勾选。")
)

type searchPick struct {
	Selected bool   `json:"selected,omitempty"`
	Format   string `json:"format,omitempty"`
	Audio    string `json:"audio,omitempty"`
}

type searchPicks struct {
	Version  int                `json:"version"`
	Revision string             `json:"revision"`
	Rows     map[int]searchPick `json:"rows"`
	Digest   string             `json:"digest,omitempty"`
}

func (s searchPicks) digest() string {
	s.Digest = ""
	raw, _ := json.Marshal(s)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

func (s searchPicks) valid(f searchRecordFile) bool {
	if s.Version != 1 || s.Revision != f.Digest || s.Rows == nil || len(s.Rows) > f.Summary.Count || s.Digest != s.digest() {
		return false
	}
	for i, row := range s.Rows {
		if i < 1 || i > f.Summary.Count || row.Format != "" && !validTrackDigest(row.Format) || row.Audio != "" && !validTrackDigest(row.Audio) {
			return false
		}
	}
	return true
}

func (p locations) savePicks(id string, picks *searchPicks) error {
	searchAccess.Lock()
	defer searchAccess.Unlock()
	dir, err := p.searchDirectory(false)
	if err != nil {
		return errPickSave
	}
	f, err := readSearchFile(dir, id)
	if err != nil || picks == nil || !picks.valid(f) {
		return errPickSave
	}
	if saveBoundedJSON(filepath.Join(dir, id+".picks"), picks, maxPickBytes) != nil {
		return errPickSave
	}
	return nil
}

func (s *searchSnapshot) readPicks(dir string, f searchRecordFile) {
	s.revision, s.stored = f.Digest, true
	raw, err := readStateBytes(filepath.Join(dir, f.Summary.ID+".picks"), maxPickBytes, nil)
	if os.IsNotExist(err) {
		return
	}
	var saved searchPicks
	if err != nil || json.Unmarshal(raw, &saved) != nil || !saved.valid(f) {
		s.Warning = strings.TrimSpace(s.Warning + " " + errPickRead.Error())
		return
	}
	for i := range s.Rows {
		item := &s.Rows[i].item
		item.Preselected = saved.Rows[i+1].Selected && !item.ReadOnly && item.selectable("")
	}
	s.picks = &saved
}

// Reserve deletion of the main record before touching the selection.
// FileDispositionInfo takes effect at close and can be withdrawn while
// the handle is open. Never unlink a selection for a locked main file.
func removeSearchFiles(dir, id string) error {
	main, picks := filepath.Join(dir, id+".json"), filepath.Join(dir, id+".picks")
	if checkTransferFile(picks) != nil {
		return errSearchRemove
	}
	path, err := windows.UTF16PtrFromString(main)
	if err != nil {
		return errSearchRemove
	}
	h, err := windows.CreateFile(path, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errSearchRemove
	}
	f := os.NewFile(uintptr(h), main)
	defer f.Close()
	remove := byte(1)
	if !privateTransferHandle(f) || windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1) != nil {
		return errSearchRemove
	}
	if err := os.Remove(picks); err != nil && !os.IsNotExist(err) {
		remove = 0
		_ = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1)
		return errSearchRemove
	}
	return nil
}

// A live catalog may contain failed inputs omitted from the saved record.
// Freeze this mapping before any verification can change the row status.
func (c *videoCatalog) preparePicks(s searchSnapshot) {
	// A failed commit can still be opened. Freeze ordinals now, even
	// though edits cannot be persisted until the retry supplies a digest.
	c.revision, c.picks = s.revision, s.picks
	c.ordinals = make([]int, len(c.rows))
	ordinal := 0
	for i, row := range c.rows {
		if !s.stored && !storedSearchRow(row) {
			continue
		}
		ordinal++
		c.ordinals[i] = ordinal
	}
}

// A separate audio menu can change its first entry. A video choice should
// then match the video stream independently of that default audio partner.
func videoPick(f formatOption) string {
	if f.Video != nil {
		f.selector, _, _ = strings.Cut(f.selector, "+")
		f.AudioCodec, f.AudioRate, f.Language = "", 0, ""
	}
	return f.trackSpec().Digest
}

func (c *videoCatalog) capturePicks(req request) (*searchPicks, error) {
	if c.id == "" || c.id != req.ID || c.revision == "" || len(c.ordinals) != len(c.rows) || req.Selected == nil ||
		len(req.Selected) > len(c.rows) || len(req.Formats) > len(c.rows) || len(req.AudioTracks) > len(c.rows) {
		return nil, errPickStale
	}
	selected := make([]bool, len(c.rows))
	for _, n := range req.Selected {
		if n < 1 || n > len(c.rows) || selected[n-1] {
			return nil, errPickStale
		}
		selected[n-1] = true
	}
	next := &searchPicks{Version: 1, Revision: c.revision, Rows: make(map[int]searchPick)}
	formats, tracks := 0, 0
	for i, row := range c.rows {
		ordinal, item := c.ordinals[i], row.item
		if ordinal == 0 || item.ReadOnly || item.LiveID != "" || !item.selectable("") {
			continue
		}
		pick := searchPick{Selected: selected[i]}
		if c.picks != nil {
			old := c.picks.Rows[ordinal]
			// Reopening and toggling pending rows must not reset a saved variant.
			if item.Status != "resolved" || item.PickChanged && !(req.Confirmed && pick.Selected) {
				pick.Format, pick.Audio = old.Format, old.Audio
			}
		}
		if n, ok := req.Formats[i+1]; ok {
			if n < 1 || n > len(item.Options) || item.Status != "resolved" {
				return nil, errPickStale
			}
			pick.Format = videoPick(item.Options[n-1])
			if pick.Format == "" {
				return nil, errPickStale
			}
			formats++
		}
		if n, ok := req.AudioTracks[i+1]; ok {
			if n < 1 || n > len(item.AudioTracks) || item.Status != "resolved" {
				return nil, errPickStale
			}
			pick.Audio = item.AudioTracks[n-1].standalone().trackSpec().Digest
			if pick.Audio == "" {
				return nil, errPickStale
			}
			tracks++
		}
		if pick != (searchPick{}) {
			next.Rows[ordinal] = pick
		}
	}
	if formats != len(req.Formats) || tracks != len(req.AudioTracks) {
		return nil, errPickStale
	}
	next.Digest = next.digest()
	c.picks = next
	return next, nil
}

func (c *videoCatalog) applyPicks(item *itemView) {
	if c.picks == nil || item.Link < 1 || item.Link > len(c.ordinals) || item.Status != "resolved" {
		return
	}
	pick := c.picks.Rows[c.ordinals[item.Link-1]]
	item.OriginalFormat, item.OriginalAudio, item.PickChanged = 0, 0, false
	if pick.Format != "" {
		for i, f := range item.Options {
			if videoPick(f) == pick.Format {
				item.OriginalFormat = i + 1
				break
			}
		}
		item.PickChanged = item.OriginalFormat == 0
	}
	if pick.Audio != "" {
		for i, a := range item.AudioTracks {
			if a.standalone().trackSpec().Digest == pick.Audio {
				item.OriginalAudio = i + 1
				break
			}
		}
		item.PickChanged = item.PickChanged || item.OriginalAudio == 0
	}
}
