package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

var errStorageRedirect = errors.New("redirected storage directory")

// The path may not exist yet. Check each existing parent before creating or
// deleting anything, including junctions that point at an absent subfolder.
func storagePath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("invalid storage path")
	}
	for dir := path; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() || storageLink(info) {
			return errStorageRedirect
		}
	}
	return nil
}

func storageLink(info os.FileInfo) bool {
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return !ok || attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func stateFile(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || storageLink(info) {
		return errors.New("invalid state file")
	}
	return nil
}

// Check the opened file before allocating. Read one extra byte so a record
// that shrinks or grows during the read cannot be accepted as a snapshot.
// Directory scans may reuse scratch, other readers pass nil.
func readStateBytes(name string, limit int64, scratch []byte) ([]byte, error) {
	if err := stateFile(name); err != nil {
		return nil, err
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() < 1 || info.Size() > limit || !privateTransferHandle(f) {
		return nil, errors.New("invalid state file")
	}
	n := int(info.Size())
	if cap(scratch) < n+1 {
		scratch = make([]byte, n+1)
	}
	if got, err := io.ReadFull(f, scratch[:n+1]); got != n || err != io.ErrUnexpectedEOF {
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return nil, err
		}
		return nil, errors.New("incomplete or changing state file")
	}
	return scratch[:n], nil
}

// A hard link looks like a regular file. Only a private file may be
// truncated or extended in place. Check the open handle before writing.
func privateTransferHandle(f *os.File) bool {
	var attrs windows.ByHandleFileInformation
	return windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &attrs) == nil &&
		attrs.NumberOfLinks == 1 && attrs.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) == 0
}

func checkTransferFile(path string) error {
	if err := stateFile(path); err != nil {
		return err
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if !privateTransferHandle(f) {
		return errors.New("shared temporary file")
	}
	return nil
}

// The downloader may append to its archive, fragments and resume data.
// Completed DASH tracks can intentionally share data between routes.
func checkPartTree(dir string, writing bool) error {
	return filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if storageLink(info) {
			return errors.New("redirected temporary data")
		}
		if writing && !entry.IsDir() {
			name := strings.ToLower(entry.Name())
			if strings.HasSuffix(name, ".ids") || strings.HasSuffix(name, ".ytdl") ||
				strings.HasSuffix(name, ".part") || strings.Contains(name, ".part-frag") {
				return checkTransferFile(path)
			}
		}
		return nil
	})
}

// Preserve the desktop resume layout for existing checkpoints.
func (p locations) parts() string { return filepath.Join(p.work, "parts") }

func (p locations) prepareParts() error {
	if err := p.checkWork(); err != nil {
		return err
	}
	if err := os.MkdirAll(p.parts(), 0700); err != nil {
		return err
	}
	return checkPartTree(p.parts(), true)
}

// A positive link identifies a private slot. Zero clears the batch.
func (p locations) clearParts(link int) error {
	if err := p.checkWork(); err != nil {
		return err
	}
	slot := ""
	if link != 0 {
		slot = fmt.Sprintf("%02d", link)
	}
	dir := p.parts()
	if err := storagePath(dir); err != nil {
		return err
	}
	target := filepath.Join(dir, slot)
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		return nil
	}
	if err := storagePath(target); err != nil {
		return err
	}
	if err := checkPartTree(target, false); err != nil {
		return err
	}
	root, err := os.OpenRoot(p.work)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Join("parts", slot))
}

// 批次目录由桌面会话持有。仅核对已有目录，不在查询历史时创建目录。
func (p locations) ownedParts(id string) error {
	if !p.owns(id) || p.checkWork() != nil {
		return errors.New("unexpected batch path")
	}
	return storagePath(p.parts())
}

func (p locations) cancelled(id string) bool {
	if !p.owns(id) {
		return false
	}
	info, err := os.Lstat(filepath.Join(p.work, id+".cancelled"))
	return err == nil && info.Mode().IsRegular() && !storageLink(info) && info.Size() == 0
}

// 一条旧版整表链接可能有多份成品，不能只按已完成的链接数恢复。
// 标记只含批次身份、编号和计数，不复制任何下载链接。
type batchCompletion struct {
	ID          string         `json:"id"`
	Destination string         `json:"destination,omitempty"`
	Links       int            `json:"links"`
	Finished    batchList[int] `json:"finished"`
	Completed   int            `json:"completed"`
}

const maxCompletionBytes = 8 << 10

// task.json 已移除时，只认可程序按原格式写出的独立标记。
func validFinalMarker(id, suffix string, data []byte) bool {
	if suffix == "cancelled" {
		return len(data) == 0
	}
	var c batchCompletion
	if suffix != "completed.json" || json.Unmarshal(data, &c) != nil || c.ID != id ||
		c.Destination != "" && !validTrackDigest(c.Destination) || c.Links > maxExpandedLinks ||
		len(c.Finished) == 0 || c.Completed < len(c.Finished) {
		return false
	}
	last := 0
	for _, link := range c.Finished {
		if link <= last || link > c.Links {
			return false
		}
		last = link
	}
	raw, err := json.Marshal(c)
	return err == nil && slices.Equal(data, raw)
}

// 最后一步被占用或中断后，任务记录已经不存在。只有目录中恰好剩下一个
// 与本批次匹配的标记才可回收。全程持有原目录和原文件，不重新按路径删除。
func (p locations) clearFinalMarker() {
	if p.checkWork() != nil {
		return
	}
	open := func(path string) (*os.File, error) {
		name, err := windows.UTF16PtrFromString(extendedName(path))
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.DELETE, windows.FILE_SHARE_READ, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(h), path), nil
	}
	dir, err := open(p.work)
	if err != nil {
		return
	}
	defer dir.Close()
	if info, err := dir.Stat(); err != nil || !info.IsDir() || storageLink(info) {
		return
	}
	names, err := dir.Readdirnames(2)
	if err != nil || len(names) != 1 {
		return
	}
	id, suffix, _ := strings.Cut(names[0], ".")
	if !p.owns(id) || suffix != "completed.json" && suffix != "cancelled" {
		return
	}
	f, err := open(filepath.Join(p.work, names[0]))
	if err != nil {
		return
	}
	defer f.Close()
	if !privateTransferHandle(f) {
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCompletionBytes+1))
	if err != nil || len(data) > maxCompletionBytes || !validFinalMarker(id, suffix, data) {
		return
	}
	remove := byte(1)
	if windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &remove, 1) == nil && f.Close() == nil {
		_ = windows.SetFileInformationByHandle(windows.Handle(dir.Fd()), windows.FileDispositionInfo, &remove, 1)
	}
}

func (c batchCompletion) matches(t task) bool {
	n := len(c.Finished)
	return n > 0 && c.ID == t.ID && c.Destination == t.Destination && c.Links == len(t.URLs) &&
		n+t.removedCount() == c.Links && slices.Equal(c.Finished, t.finishedLinks()) &&
		c.Completed >= n && (len(t.Selection) == 0 || c.Completed == n)
}

func (p locations) completed(t task) (int, error) {
	if !p.owns(t.ID) || p.checkWork() != nil {
		return 0, errors.New("unexpected batch path")
	}
	raw, err := readStateBytes(filepath.Join(p.work, t.ID+".completed.json"), maxCompletionBytes, nil)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var c batchCompletion
	if json.Unmarshal(raw, &c) != nil || !c.matches(t) {
		return 0, errors.New("invalid batch completion")
	}
	return c.Completed, nil
}

func (p locations) markCompleted(t task, count int) error {
	saved, err := p.completed(t)
	if err != nil {
		return err
	}
	if saved != 0 && saved == count {
		return nil
	}
	c := batchCompletion{t.ID, t.Destination, len(t.URLs), t.finishedLinks(), count}
	if saved != 0 || !c.matches(t) {
		return errors.New("inconsistent batch completion")
	}
	return saveBoundedJSON(filepath.Join(p.work, t.ID+".completed.json"), c, maxCompletionBytes)
}

// 保存目录不属于工作目录，绝不递归删除或按扩展名猜测用户文件的归属。
func (p locations) finishBatch(t task, cancelled bool, completed ...int) error {
	if !p.owns(t.ID) {
		return errors.New("unexpected batch id")
	}
	if !cancelled {
		count := len(t.finishedLinks())
		if len(completed) > 0 {
			count = completed[0]
		}
		if err := p.markCompleted(t, count); err != nil {
			return err
		}
		return p.clearWork(t.ID, true)
	}
	if err := p.clearWork(t.ID, false); err != nil {
		return err
	}
	p.removeEmptyDestination(t)
	return nil
}

// 只对同一个已打开的原目录核验和申请移除，不按路径再打开一次。
// 无身份记录、联接、同名替换及非空目录均保留。
var emptyFolderProbes probeSet[struct{}]

func (p locations) removeEmptyDestination(t task) {
	if networkFolder(p.taskRoot(t)) {
		ctx, cancel := context.WithTimeout(context.Background(), shareTimeout)
		defer cancel()
		_, _ = emptyFolderProbes.get(ctx, p.out(t)+"\x00"+t.Destination, func() (struct{}, error) {
			p.removeOriginalFolder(ctx, t)
			return struct{}{}, nil
		})
		return
	}
	p.removeOriginalFolder(context.Background(), t)
}

func (p locations) removeOriginalFolder(ctx context.Context, t task) {
	dir := p.out(t)
	if !p.owns(t.ID) || !validTrackDigest(t.Destination) || !p.safeRoot(p.taskRoot(t)) || storagePath(dir) != nil {
		return
	}
	name, err := windows.UTF16PtrFromString(extendedName(dir))
	if err != nil {
		return
	}
	h, err := windows.CreateFile(name, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	if id, err := openedFolderIdentity(dir, h); err != nil || id != t.Destination || ctx.Err() != nil {
		return
	}
	remove := byte(1)
	_ = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, 1)
}
