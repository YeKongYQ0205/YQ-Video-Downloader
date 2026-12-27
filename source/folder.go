package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A checkpoint owns its destination even when the default changes.
func (p locations) taskRoot(t task) string { return cmp.Or(t.Root, p.root) }

// A mixed result stays open for its live rooms. Its indices must follow
// the same list we send to the renderer, even when saving the list failed.
func (c *videoCatalog) afterStart(recent []string) {
	if slices.ContainsFunc(c.rows, func(row candidate) bool { return row.item.LiveID != "" }) {
		c.recentFolders = slices.Clone(recent)
		return
	}
	c.close()
}

// A recent folder is a one-based index into this catalog's snapshot. The
// renderer cannot send arbitrary paths or reuse a selection from older results.
func (c *videoCatalog) destination(req request, root string) (string, bool) {
	if !req.UsePickedFolder && req.RecentFolder == 0 {
		return root, true
	}
	if req.ID == "" || req.ID != c.id {
		return "", false
	}
	if req.UsePickedFolder {
		return c.pickedFolder, req.RecentFolder == 0 && c.pickedFolder != ""
	}
	if req.RecentFolder < 1 || req.RecentFolder > len(c.recentFolders) {
		return "", false
	}
	return c.recentFolders[req.RecentFolder-1], true
}

var errFolderUnavailable = errors.New("此文件夹不可用，请检查连接或选择其他位置。")
var rootProbes probeSet[struct{}]

// Run after the picker returns, outside the command loop. The owner
// rechecks the catalog or draft ticket before committing any late result.
func (p locations) validateChoice(ctx context.Context, choice folderResult) folderResult {
	if choice.err != nil || choice.folder == "" {
		return choice
	}
	var err error
	if networkFolder(choice.folder) {
		ctx, cancel := context.WithTimeout(ctx, shareTimeout)
		defer cancel()
		_, err = rootProbes.get(ctx, strings.ToLower(choice.folder), func() (struct{}, error) {
			return struct{}{}, p.prepareRoot(choice.folder)
		})
	} else {
		err = p.prepareRoot(choice.folder)
	}
	if err != nil {
		return folderResult{err: errFolderUnavailable}
	}
	return choice
}

func (p locations) batchFolderChoice(c *videoCatalog, id string, choice folderResult) view {
	v := view{Status: "folderChoice", Reply: "chooseBatch", ID: id}
	switch {
	case id == "" || id != c.id:
		v.Warning = "检索结果已变化，请重新选择下载位置。"
	case choice.err == errFolderUnavailable:
		v.Warning = choice.err.Error()
	case choice.err != nil:
		v.Warning = "无法打开文件夹选择窗口，请重试。"
	case choice.folder == "":
		// Cancelling the native picker keeps the choice visible in the dialog.
	case !p.safeRoot(choice.folder):
		v.Warning = "此文件夹不可用，请选择其他保存位置。"
	default:
		c.pickedFolder = choice.folder
		v.Folder = choice.folder
	}
	return v
}

const (
	maxRecentFolders = 10
	maxFolderBytes   = maxFrame / 2
)

func (p locations) recentPath() string {
	return filepath.Join(p.stateRoot(), "recent-folders.json")
}

// Keep base directories only. Checking every drive for availability at startup
// would block on disconnected shares. The selected directory is checked in review.
func (p locations) folderList(paths []string) []string {
	remaining := maxFolderBytes
	var list []string
	for _, path := range paths {
		if slices.ContainsFunc(list, func(other string) bool { return strings.EqualFold(path, other) }) || !p.safeRoot(path) {
			continue
		}
		encoded, err := json.Marshal(path)
		if err != nil || len(encoded)+2 > remaining {
			continue
		}
		remaining -= len(encoded) + 2
		list = append(list, path)
		if len(list) == maxRecentFolders {
			break
		}
	}
	return list
}

func (p locations) loadRecentFolders() []string {
	name := p.recentPath()
	if p.checkStateRoot() != nil {
		return nil
	}
	raw, err := readStateBytes(name, maxFolderBytes, nil)
	var paths []string
	if os.IsNotExist(err) {
		// First run after an upgrade. Receipts are already newest first.
		s, err := p.history().snapshot()
		if err != nil {
			return nil
		}
		paths = make([]string, len(s.rows))
		for i := range s.rows {
			paths[i] = s.rows[i].Root
		}
	} else if err != nil || json.Unmarshal(raw, &paths) != nil {
		return nil
	}
	return p.folderList(paths)
}

func (p locations) rememberFolder(previous []string, root string) ([]string, error) {
	list := p.folderList(append([]string{root}, previous...))
	if err := p.checkStateRoot(); err != nil {
		return list, err
	}
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		return list, err
	}
	return list, saveBoundedJSON(p.recentPath(), list, maxFolderBytes)
}

// The UI only receives a ticket. A draft path must originate in the native
// picker or the desktop default and is checked again when the user saves.
type folderDraft struct {
	folder string
	ticket int
	reset  bool
}

func (d *folderDraft) preview(p locations, action string, choice folderResult) view {
	v := view{Status: "folderDraft", Reply: action}
	switch {
	case choice.err != nil:
		v.Warning = "无法打开文件夹选择窗口，请重试。"
	case choice.folder == "":
	case !p.safeRoot(choice.folder):
		v.Warning = "此位置不可用，请选择其他文件夹。"
	default:
		d.folder = choice.folder
		d.reset = action == "defaultFolder"
		d.ticket++
		v.Ticket, v.Folder, v.Custom = d.ticket, d.folder, !d.reset
	}
	return v
}

func (d *folderDraft) apply(p locations, ticket int) (string, error) {
	if d.folder == "" || d.ticket != ticket {
		return "", errors.New("保存位置已变化，请重新选择文件夹。")
	}
	if err := p.storeFolder(d.folder, d.reset); err != nil {
		return "", errors.New("无法保存此位置，请检查目录权限或选择其他文件夹。")
	}
	root := d.folder
	d.folder = ""
	return root, nil
}

// The preference lives outside active/ and batches/ and contains only a folder path.
// An empty preference follows the current desktop default.
func (p locations) preference() string {
	return filepath.Join(p.stateRoot(), "folder.json")
}

func (p locations) loadRoot() (string, error) {
	root, _, err := p.rootPreference()
	return root, err
}

func (p locations) rootPreference() (string, bool, error) {
	if err := p.checkStateRoot(); err != nil {
		return p.root, false, err
	}
	data, err := readStateBytes(p.preference(), maxFolderBytes, nil)
	if os.IsNotExist(err) {
		return p.root, false, nil
	}
	if err != nil {
		return p.root, false, err
	}
	var root string
	if err := json.Unmarshal(data, &root); err != nil {
		return p.root, false, err
	}
	if root != "" && !p.safeRoot(root) {
		return p.root, false, errors.New("invalid saved folder")
	}
	return cmp.Or(root, p.root), root != "", nil
}

func (p locations) saveRoot(root string) error {
	if err := p.checkStateRoot(); err != nil {
		return err
	}
	if root != p.root {
		if err := p.prepareRoot(root); err != nil {
			return err
		}
	}
	return p.storeReviewedRoot(root)
}

func (p locations) storeReviewedRoot(root string) error {
	return p.storeFolder(root, false)
}

// Only an explicit reset follows the built-in default across drive changes.
func (p locations) storeFolder(root string, reset bool) error {
	if !p.safeRoot(root) || p.checkStateRoot() != nil {
		return errors.New("invalid destination")
	}
	if reset {
		root = ""
	}
	if err := os.MkdirAll(p.stateRoot(), 0700); err != nil {
		return err
	}
	return saveBoundedJSON(p.preference(), root, maxFolderBytes)
}

// Never place user media inside the temporary state cleared on completion.
func (p locations) safeRoot(root string) bool {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || strings.ContainsRune(root, 0) {
		return false
	}
	for _, name := range []string{"active", "batches", "search-results"} {
		rel, err := filepath.Rel(filepath.Join(p.stateRoot(), name), root)
		if err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return false
		}
	}
	return true
}

func (p locations) prepareRoot(root string) error {
	if !p.safeRoot(root) {
		return errors.New("invalid destination")
	}
	if err := storagePath(root); err != nil {
		return err
	}
	// Only the built-in default may be created automatically. If a removable
	// drive goes away, leave the batch in place until it becomes available.
	if root == p.root {
		if err := os.MkdirAll(root, 0755); err != nil {
			return err
		}
		if err := storagePath(root); err != nil {
			return err
		}
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() || !p.safeRoot(real) {
		return errors.New("unavailable destination")
	}
	return nil
}
