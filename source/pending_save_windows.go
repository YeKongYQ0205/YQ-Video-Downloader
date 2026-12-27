package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows"
)

// This is a write-ahead record, independent of the downloader's archive
// and the receipt for a staged (still to be muxed) input. Source is a
// validated relative name under this item's private working directory.
type pendingSave struct {
	Batch       string      `json:"batch"`
	Link        int         `json:"link"`
	Destination string      `json:"destination"`
	Source      string      `json:"source"`
	File        savedOutput `json:"file"`
	ExtraAudio  bool        `json:"extraAudio,omitempty"`
	Copy        *copyProof  `json:"copy,omitempty"`
}

func (p locations) pending(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.pending.json", i+1))
}

var transferProduct = regexp.MustCompile(`^(dy-[0-9a-f]{32}\.part|merge-[0-9]+\.mp4|voice-[0-9]+\.m4a)$`)

func (p locations) pendingSource(t task, i int, rel string) (string, error) {
	if !filepath.IsLocal(rel) || rel != filepath.Clean(rel) || !singleFileName(filepath.Base(rel)) {
		return "", errOutputConflict
	}
	src := filepath.Join(p.parts(), rel)
	dir := filepath.Dir(src)
	if dir == p.readyDir(t, i) || dir == p.materialPath(i) {
		if !validOutputName(filepath.Base(src)) {
			return "", errOutputConflict
		}
	} else {
		root := p.parts()
		if len(t.URLs) > 1 && t.Concurrency != 0 {
			root = filepath.Join(root, fmt.Sprintf("%02d", i+1))
		}
		if dir != root || !transferProduct.MatchString(filepath.Base(src)) {
			return "", errOutputConflict
		}
	}
	if storagePath(dir) != nil || checkTransferFile(src) != nil {
		return "", errOutputConflict
	}
	return src, nil
}

func (p locations) beginSave(ctx context.Context, t task, i int, src string, f savedOutput) (pendingSave, error) {
	return p.beginOutputSave(ctx, t, i, src, f, false)
}

func (p locations) beginOutputSave(ctx context.Context, t task, i int, src string, f savedOutput, extraAudio bool) (pendingSave, error) {
	var s pendingSave
	if i < 0 || i >= len(t.URLs) || p.ownedParts(t.ID) != nil || !validOutputName(f.Name) || !f.validSpec() ||
		f.Staged || f.Unavailable || extraAudio && !t.validExtraAudio(f) {
		return s, errOutputConflict
	}
	if t.existing[strings.ToLower(f.Name)] {
		f.Name = p.batchConflictName(ctx, t, i, f.Name, extraAudio)
		if f.Name == "" {
			return s, errOutputConflict
		}
	}
	if _, err := os.Lstat(p.pending(i)); !os.IsNotExist(err) {
		return s, errOutputConflict
	}
	rel, err := filepath.Rel(p.parts(), src)
	if err != nil {
		return s, errOutputConflict
	}
	if path, e := p.pendingSource(t, i, rel); e != nil || path != src {
		return s, errOutputConflict
	}
	before, err := regularFileInfo(filepath.Dir(src), filepath.Base(src))
	if err != nil {
		return s, err
	}
	f.Hash, err = regularDigest(ctx, filepath.Dir(src), before)
	if err != nil {
		return s, err
	}
	f.Modified, f.Size = before.Modified, before.Size
	if t.Destination == "" {
		t.Destination, err = folderIdentity(p.out(t))
		if err != nil {
			return s, err
		}
	}
	s = pendingSave{Batch: t.ID, Link: i + 1, Destination: t.Destination, Source: rel, File: f, ExtraAudio: extraAudio}
	if err = saveBoundedJSON(p.pending(i), s, maxOutputBytes); err != nil {
		return s, errProgressWrite
	}
	return s, nil
}

var errFileTooLarge = errors.New(fatLimitMessage)
var errProgressWrite = errors.New("任务记录写入失败。已停止新增写入，请检查本地资料目录的空间和权限。")

func (p locations) readPendingSave(t task, i int) (pendingSave, error) {
	var s pendingSave
	raw, err := readStateBytes(p.pending(i), maxOutputBytes, nil)
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil || s.Batch != t.ID || s.Link != i+1 || s.Destination != t.Destination ||
		!validTrackDigest(s.Destination) || !validOutputName(s.File.Name) || !s.File.validSpec() ||
		!s.Copy.valid() || !validTrackDigest(s.File.Hash) || s.File.Size <= 0 || s.File.Staged || s.File.Unavailable ||
		s.ExtraAudio && !t.validExtraAudio(s.File) {
		return pendingSave{}, errOutputConflict
	}
	return s, nil
}

func (p locations) recoverSave(ctx context.Context, t task, i int) error {
	if p.ownedParts(t.ID) != nil {
		return errOutputConflict
	}
	s, err := p.readPendingSave(t, i)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	leave, waitErr := t.pool.enterWork(ctx, t.ID)
	if waitErr != nil {
		return waitErr
	}
	defer leave()
	return p.commitSave(ctx, t, i, s, true)
}

func (p locations) publishMedia(ctx context.Context, t task, i int, src string, f savedOutput) error {
	return p.publishOutput(ctx, t, i, src, f, false)
}

func (p locations) publishOutput(ctx context.Context, t task, i int, src string, f savedOutput, extraAudio bool) error {
	s, err := p.beginOutputSave(ctx, t, i, src, f, extraAudio)
	if err != nil {
		return err
	}
	t.Destination = s.Destination
	return p.commitSave(ctx, t, i, s, false)
}

// If the move succeeded before a crash, only a matching digest allows us
// to complete the receipt. Neither a matching size nor the name is proof.
func (p locations) commitSave(ctx context.Context, t task, i int, s pendingSave, recovering bool) error {
	src, err := p.pendingSource(t, i, s.Source)
	if err != nil {
		return err
	}
	if err = p.checkDestination(t); err != nil {
		return err
	}
	f := s.File
	dst := filepath.Join(p.out(t), f.Name)
	if f.Size >= 4<<30 {
		if block, _ := fileLimit(fileSystemName(p.out(t)), []sizeEstimate{{Bytes: f.Size}}); block != "" {
			return errFileTooLarge
		}
	}
	actual, err := outputInfo(p.out(t), f.Name)
	if err == nil && s.Copy == nil {
		// 可从旧版重名失败恢复。先把新名称持久化，再移动，保证中断后仍能核对。
		if alt := p.batchConflictName(ctx, t, i, f.Name, s.ExtraAudio); alt != "" {
			before, e := regularFileInfo(filepath.Dir(src), filepath.Base(src))
			if e != nil || before.Size != f.Size || before.Modified != f.Modified {
				return errOutputConflict
			}
			f.Name, s.File.Name = alt, alt
			if saveBoundedJSON(p.pending(i), s, maxOutputBytes) != nil {
				return errProgressWrite
			}
			dst = filepath.Join(p.out(t), alt)
			actual, err = outputInfo(p.out(t), alt)
			// 刚改名的目标还没有发布过，不能接管此时碰巧出现的同名文件。
			if err == nil {
				return errOutputConflict
			}
		}
	}
	switch {
	case err == nil:
		if !recovering || actual.Size != f.Size {
			return errOutputConflict
		}
		digest, e := mediaDigest(ctx, p.out(t), actual)
		if e != nil {
			return e
		}
		if digest != f.Hash {
			return errOutputConflict
		}
	case os.IsNotExist(err):
		before, e := regularFileInfo(filepath.Dir(src), filepath.Base(src))
		if e != nil || before.Size != f.Size || before.Modified != f.Modified {
			return errOutputConflict
		}
		if recovering {
			digest, e := regularDigest(ctx, filepath.Dir(src), before)
			if e != nil {
				return e
			}
			if digest != f.Hash {
				return errOutputConflict
			}
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		if s.Copy == nil && strings.EqualFold(filepath.VolumeName(src), filepath.VolumeName(dst)) {
			if err = p.checkDestination(t); err == nil {
				done := t.pool.measureWrite(t.ID)
				err = moveNew(src, dst)
				done()
			}
		} else {
			err = p.copyAndCommit(ctx, t, src, dst, s)
		}
		if err != nil {
			return err
		}
		actual, err = outputInfo(p.out(t), f.Name)
		if err != nil {
			return err
		}
		if actual.Size != f.Size {
			return errOutputConflict
		}
	default:
		return err
	}
	if err = p.checkDestination(t); err != nil {
		return err
	}
	f.Modified = actual.Modified
	if s.ExtraAudio {
		if saveBoundedJSON(p.audioReceipt(i), f, sidecarBytes) != nil {
			return errProgressWrite
		}
	} else if err = p.recordPrimary(t, i, f); err != nil {
		return err
	}
	if err = os.Remove(p.pending(i)); err != nil && !os.IsNotExist(err) {
		return errProgressWrite
	}
	return nil
}

func (p locations) recordPrimary(t task, i int, f savedOutput) error {
	records, err := p.readOutputs(t, i)
	if err != nil {
		return errProgressWrite
	}
	if len(t.Selection) > 0 || t.processVideo(i) {
		records = []savedOutput{f}
	} else {
		replaced := false
		for j, other := range records {
			if strings.EqualFold(other.Name, f.Name) {
				if other.Hash != f.Hash {
					return errOutputConflict
				}
				records[j], replaced = f, true
			}
		}
		if !replaced {
			records = append(records, f)
		}
	}
	if len(records) > maxExpandedLinks || saveBoundedJSON(p.receipt(i), records, maxOutputBytes) != nil {
		return errProgressWrite
	}
	return nil
}

func moveNew(src, dst string) error {
	from, e1 := windows.UTF16PtrFromString(extendedName(src))
	to, e2 := windows.UTF16PtrFromString(extendedName(dst))
	if e1 != nil || e2 != nil {
		return errOutputConflict
	}
	err := windows.MoveFileEx(from, to, 0)
	if os.IsExist(err) {
		return errOutputConflict
	}
	return err
}

// Never expose a partially written final name. The destination copy must
// pass a fresh read after flush, before the no-replace move.
func (p locations) copyAndCommit(ctx context.Context, t task, src, dst string, s pendingSave) error {
	f := s.File
	if err := ctx.Err(); err != nil {
		return err
	}
	if filepath.Dir(dst) != p.out(t) || filepath.Base(dst) != f.Name || !validOutputName(f.Name) {
		return errOutputConflict
	}
	if err := p.checkDestination(t); err != nil {
		return err
	}
	space, err := readSpace(p.out(t), false)
	if err != nil {
		return err
	}
	if f.Size <= 0 {
		return errOutputConflict
	}
	tmp, offset, err := p.reopenCopy(t, s, true)
	if err != nil {
		return err
	}
	fresh := tmp == nil
	if !fresh {
		defer tmp.Close()
	}
	if space.free < uint64(f.Size-offset) {
		return windows.ERROR_DISK_FULL
	}
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer input.Close()
	if !privateTransferHandle(input) {
		return errOutputConflict
	}
	if fresh {
		tmp, err = p.createCopy(t, &s)
		if err != nil {
			return err
		}
		defer tmp.Close()
	} else if err = verifyCopyPrefix(ctx, input, tmp, offset); err != nil {
		return err
	}
	path := tmp.Name()
	original, err := tmp.Stat()
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if fresh && !published && s.Copy != nil {
			tmp.Close()
			p.discardCopy(t, path, original)
		}
	}()
	if err = copyLocalMedia(ctx, monitoredWriter{tmp, t.pool, t.ID}, input); err != nil {
		return err
	}
	done := t.pool.measureWrite(t.ID)
	err = tmp.Sync()
	done()
	if err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	actual, err := regularFileInfo(p.out(t), filepath.Base(path))
	if err != nil {
		return err
	}
	if actual.Size != f.Size {
		return errOutputConflict
	}
	digest, err := regularDigest(ctx, p.out(t), actual)
	if err != nil {
		return err
	}
	if digest != f.Hash {
		return errOutputConflict
	}
	if err = p.checkDestination(t); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	current, err := os.Lstat(path)
	if err != nil || storageLink(current) || !os.SameFile(original, current) {
		return errOutputConflict
	}
	err = moveNew(path, dst)
	published = err == nil
	return err
}

// Freshly muxed products are still needed while their receipt is pending.
func (p locations) discardProductUnlessPending(i int, path string) {
	if _, err := os.Lstat(p.pending(i)); os.IsNotExist(err) {
		_ = os.Remove(path)
	}
}

type monitoredWriter struct {
	file *os.File
	pool *transferSlots
	id   string
}

func (w monitoredWriter) Write(b []byte) (int, error) {
	done := w.pool.measureWrite(w.id)
	defer done()
	return w.file.Write(b)
}
