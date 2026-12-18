package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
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

// Check partial files before handing an existing batch to the downloader.
func checkPartTree(dir string) error {
	return filepath.WalkDir(dir, func(_ string, entry os.DirEntry, err error) error {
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
	return checkPartTree(p.parts())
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
	if err := checkPartTree(target); err != nil {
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
