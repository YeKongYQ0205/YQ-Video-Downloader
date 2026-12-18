package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 主文件和每个附件独立核对。只在本批次的 parts 中记录单层文件名及其属性。
type sidecarFiles map[string]savedOutput

func (t task) wantsExtras() bool { return t.Cover || len(t.Subtitles) > 0 }

func (t task) extras() []string {
	kinds := slices.Clone(t.Subtitles)
	if t.Cover {
		kinds = append(kinds, "cover")
	}
	return kinds
}

func validSidecar(kind, name string) bool {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || strings.ContainsAny(name, "/\\:\x00") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(name))
	if kind == "cover" {
		return slices.Contains([]string{".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif"}, ext)
	}
	return ext == ".srt" && validOutputOptions("extras", "", false, []string{kind})
}

func sidecarInfo(dir, kind, name string) (savedOutput, error) {
	if !validSidecar(kind, name) || storagePath(dir) != nil {
		return savedOutput{}, errOutputConflict
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return savedOutput{}, err
	}
	if !info.Mode().IsRegular() || storageLink(info) || info.Size() == 0 {
		return savedOutput{}, errOutputConflict
	}
	return savedOutput{Name: name, Size: info.Size(), Modified: info.ModTime().UnixNano()}, nil
}

func (p locations) sidecarPath(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.extras.json", i+1))
}

func (p locations) readSidecars(i int) (sidecarFiles, error) {
	path := p.sidecarPath(i)
	if err := stateFile(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return make(sidecarFiles), nil
	}
	var files sidecarFiles
	if err != nil || len(data) > 64<<10 || json.Unmarshal(data, &files) != nil || files == nil || len(files) > 6 {
		return nil, errOutputConflict
	}
	for kind, f := range files {
		if !validSidecar(kind, f.Name) || f.Size <= 0 {
			return nil, errOutputConflict
		}
	}
	return files, nil
}

func (files sidecarFiles) missing(dir string, kinds []string) ([]string, error) {
	var missing []string
	for _, kind := range kinds {
		file, ok := files[kind]
		if !ok {
			missing = append(missing, kind)
			continue
		}
		actual, err := sidecarInfo(dir, kind, file.Name)
		if os.IsNotExist(err) {
			missing = append(missing, kind)
			continue
		}
		if err != nil || file != actual {
			return nil, errOutputConflict
		}
	}
	return missing, nil
}

func (p locations) completeCount(t task, i int) int {
	n := 1
	if t.Mode != "extras" {
		n = p.verifiedCount(t, i)
	}
	if n > 0 && t.wantsExtras() {
		files, err := p.readSidecars(i)
		if err != nil {
			return 0
		}
		if missing, err := files.missing(p.out(t), t.extras()); err != nil || len(missing) != 0 {
			return 0
		}
	}
	return n
}

func (p locations) saveExtras(ctx context.Context, t task, i int, v *view, report func(view)) string {
	if !t.wantsExtras() {
		return ""
	}
	dir := p.out(t)
	if p.ownedParts(t.ID) != nil || p.prepareRoot(dir) != nil {
		return outputMissing
	}
	files, err := p.readSidecars(i)
	if err != nil {
		return "附件记录无法核对，请检查下载目录。"
	}
	needed, err := files.missing(dir, t.extras())
	if err != nil {
		return "原附件已修改，保留原文件。请将它移走再重试。"
	}
	if len(needed) == 0 {
		return ""
	}
	stem := ""
	prefix := ""
	if t.Mode == "extras" {
		stem = t.stem(i, 0, "")
		v.Title = stem
	} else {
		media, err := p.readOutputs(t, i)
		if err != nil || len(media) != 1 {
			return outputMissing
		}
		stem = strings.TrimSuffix(media[0].Name, filepath.Ext(media[0].Name))
		prefix = "视频已保存，"
		if t.Mode == "audio" {
			prefix = "音频已保存，"
		}
	}
	v.Status, v.Speed, v.ETA, v.Bytes, v.Size = "downloading", 0, 0, 0, 0
	v.Format = "附件"
	v.Message = prefix + "正在保存附件"
	report(*v)
	record := func(kind, name string) error {
		if !slices.Contains(needed, kind) || p.ownedParts(t.ID) != nil {
			return errOutputConflict
		}
		info, err := sidecarInfo(dir, kind, name)
		if err != nil {
			return err
		}
		files[kind] = info
		return saveJSON(p.sidecarPath(i), files)
	}
	msg := fetchAttachments(ctx, p, t, i, stem, needed, record)
	if ctx.Err() != nil {
		return ""
	}
	if msg != "" {
		return prefix + msg
	}
	if p.completeCount(t, i) != 1 {
		return prefix + "附件未能核对，请重试。"
	}
	return ""
}

func (p locations) finishItem(ctx context.Context, t task, i int, v *view, report func(view)) bool {
	if msg := p.saveExtras(ctx, t, i, v, report); msg != "" {
		v.Message, v.Completed = msg, 0
		return false
	}
	if t.wantsExtras() && ctx.Err() != nil {
		return false
	}
	v.Completed = p.completeCount(t, i)
	v.Message = ""
	if v.Completed == 0 {
		v.Message = outputMissing
		return false
	}
	return true
}
