package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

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
			return errors.New("redirected storage directory")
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
	if err != nil || info.Size() < 1 || info.Size() > limit || !privateTransferHandle(f) {
		return nil, errors.New("invalid state file")
	}
	n := int(info.Size())
	if cap(scratch) < n+1 {
		scratch = make([]byte, n+1)
	}
	if got, err := io.ReadFull(f, scratch[:n+1]); got != n || err != io.ErrUnexpectedEOF {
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

// 保存目录不属于工作目录，绝不递归删除或按扩展名猜测用户文件的归属。
func (p locations) finishBatch(t task, cancelled bool) error {
	if !p.owns(t.ID) {
		return errors.New("unexpected batch id")
	}
	if !cancelled {
		return p.cleanup()
	}
	if err := p.clearWork(t.ID); err != nil {
		return err
	}
	if p.safeRoot(p.taskRoot(t)) && storagePath(p.out(t)) == nil {
		// RemoveDirectory 只接受空目录，即使路径刚好被换成同名文件也会保留。
		if name, err := windows.UTF16PtrFromString(p.out(t)); err == nil {
			_ = windows.RemoveDirectory(name)
		}
	}
	return nil
}
