package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 主文件和每个附件独立核对。只在本批次的 parts 中记录单层文件名及其属性。
type sidecarFiles map[string]savedOutput

const sidecarBytes = 64 << 10

var errAssetReceipt = fmt.Errorf("invalid attachment receipt: %w", errOutputConflict)

// 记录本身为空、超长或读取不完整时也要保留进度。文件系统错误原样
// 交给调用方，区分文件不存在、占用、权限不足等情况。
func readAssetReceipt(path string, limit int64) ([]byte, error) {
	data, err := readStateBytes(path, limit, nil)
	var pathErr *os.PathError
	if err != nil && !os.IsNotExist(err) && !errors.As(err, &pathErr) {
		return nil, errAssetReceipt
	}
	return data, err
}

func (t task) wantsExtras() bool {
	return t.Cover || t.Caption || len(t.Subtitles) > 0 || len(t.Danmaku) > 0 || t.Chapters
}

func (t task) extras(i int) []string {
	if !t.wantsExtras() {
		return nil
	}
	kinds := slices.Clone(t.Subtitles)
	if kind, _ := douyinTarget(t.URLs[i]); kind == "note" || kind == "video" {
		kinds = nil
		if t.Caption {
			kinds = append(kinds, "caption")
		}
	}
	if t.hasComments(i) {
		if t.SaveMode != "embed" || t.DanmakuExternal {
			for _, f := range t.Danmaku {
				kinds = append(kinds, "danmaku-"+f)
			}
		}
		if t.embedComments(i) && !slices.Contains(kinds, "danmaku-ass") {
			kinds = append(kinds, "danmaku-ass")
		}
	}
	if t.chapterSource(i) {
		kinds = append(kinds, "chapters")
	}
	if t.Cover {
		kinds = append(kinds, "cover")
	}
	return kinds
}

func validSidecar(kind, name string) bool {
	if !singleFileName(name) {
		return false
	}
	ext := strings.ToLower(filepath.Ext(name))
	if isDanmaku(kind) {
		return ext == "."+strings.TrimPrefix(kind, "danmaku-")
	}
	if kind == "chapters" {
		return name == "chapters.json"
	}
	if kind == "caption" {
		return ext == ".txt"
	}
	if kind == "cover" {
		return slices.Contains([]string{".jpg", ".jpeg", ".png", ".webp", ".gif", ".avif"}, ext)
	}
	return ext == ".srt" && subtitleLabels[kind] != ""
}

func sidecarInfo(dir, kind, name string) (savedOutput, error) {
	if !validSidecar(kind, name) {
		return savedOutput{}, errOutputConflict
	}
	if err := storagePath(dir); err != nil {
		return savedOutput{}, err
	}
	return regularFileInfo(dir, name)
}

func (p locations) sidecarPath(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.extras.json", i+1))
}

func (p locations) readSidecars(i int) (sidecarFiles, error) {
	data, err := readAssetReceipt(p.sidecarPath(i), sidecarBytes)
	if os.IsNotExist(err) {
		return make(sidecarFiles), nil
	}
	if err != nil {
		return nil, err
	}
	var files sidecarFiles
	if json.Unmarshal(data, &files) != nil || files == nil || len(files) > maxAssets {
		return nil, errAssetReceipt
	}
	for kind, f := range files {
		if f.Unavailable && f == (savedOutput{Unavailable: true}) && attachmentLabel(kind) != "" {
			continue
		}
		if f.Unavailable || len(f.Language) > 48 || !validSidecar(kind, f.Name) || f.Size <= 0 {
			return nil, errAssetReceipt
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
		if err != nil || !file.matches(actual) {
			return nil, errOutputConflict
		}
	}
	return missing, nil
}

func (p locations) completeCount(t task, i int) int {
	n, _ := p.checkedCount(t, i)
	return n
}

func (p locations) checkedCount(t task, i int) (int, error) {
	t = t.forItem(i)
	if t.ExtraAudio {
		if f, err := p.readExtraAudio(t, i); err != nil || f.Name == "" && !f.Unavailable {
			return 0, err
		}
	}
	return p.primaryCount(t, i)
}

func (p locations) primaryCount(t task, i int) (int, error) {
	n := 1
	if t.album(i) {
		if _, missing, err := p.albumFiles(t, i); err != nil || len(missing) != 0 {
			return 0, err
		}
	} else if t.Mode != "extras" {
		files, err := p.checkedMedia(t, i)
		if err != nil || len(files) == 0 {
			return 0, err
		}
		n = len(files)
		if t.processVideo(i) && (n != 1 || files[0].Staged || !files[0].Processed) {
			return 0, nil
		}
	}
	kinds := t.extras(i)
	if t.Mode == "extras" && len(kinds) == 0 {
		return 0, nil
	}
	if len(kinds) > 0 {
		files, err := p.readSidecars(i)
		if err != nil {
			return 0, err
		}
		if t.Mode == "extras" && !slices.ContainsFunc(kinds, func(k string) bool { return files[k].Name != "" }) {
			return 0, nil
		}
		if missing, err := p.missingAssets(t, i, files, kinds); err != nil || len(missing) != 0 {
			return 0, err
		}
	}
	return n, nil
}

func (p locations) saveExtras(ctx context.Context, t task, i int, v *view, report func(view)) string {
	if !t.wantsExtras() {
		return ""
	}
	kinds := t.extras(i)
	if len(kinds) == 0 {
		if t.Mode == "extras" {
			return "所选附件不适用于本作品。抖音可保存封面和文案，暂不支持字幕。"
		}
		return ""
	}
	dir := p.itemDir(t, i)
	if p.ownedParts(t.ID) != nil || p.prepareRoot(dir) != nil {
		return outputMissing
	}
	files, err := p.readSidecars(i)
	if err != nil {
		return "附件记录无法核对，请检查下载目录。"
	}
	// 明确重试失败的仅附件任务时，只重新查询先前未提供的附件。
	// 暂停、断网续传仍沿用已有判断，成功文件继续通过回执核对。
	if t.Mode == "extras" && t.retryAssets[i] {
		for _, kind := range kinds {
			if files[kind].Unavailable {
				delete(files, kind)
			}
		}
	}
	needed, err := p.missingAssets(t, i, files, kinds)
	if err != nil {
		return "原附件已修改，保留原文件。请将它移走再重试。"
	}
	if len(needed) == 0 {
		if t.Mode == "extras" && !slices.ContainsFunc(kinds, func(k string) bool { return files[k].Name != "" }) {
			return "来源未提供所选附件。"
		}
		return ""
	}
	stem := ""
	prefix := ""
	if t.Mode == "extras" {
		stem = t.stem(i, 0, "")
		v.Title = stem
	} else if t.album(i) {
		stem = "作品"
		prefix = "图片已保存，"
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
	lang := files["auto"].Language
	t.autoLang = &lang
	record := func(kind, name string) error {
		if !slices.Contains(needed, kind) || p.ownedParts(t.ID) != nil {
			return errOutputConflict
		}
		if name == "" && t.OutputVersion > 0 {
			files[kind] = savedOutput{Unavailable: true}
			return saveBoundedJSON(p.sidecarPath(i), files, sidecarBytes)
		}
		info, err := sidecarInfo(p.assetDir(t, i, kind), kind, name)
		info.Staged = t.internalAsset(kind) && !t.album(i)
		if kind == "auto" && len(lang) <= 48 {
			info.Language = lang
		}
		if err != nil {
			return err
		}
		files[kind] = info
		return saveBoundedJSON(p.sidecarPath(i), files, sidecarBytes)
	}
	msg := fetchExportAssets(ctx, p, t, i, stem, needed, record)
	if ctx.Err() != nil {
		return ""
	}
	if msg != "" {
		return prefix + msg
	}
	if t.Mode == "extras" && !slices.ContainsFunc(kinds, func(k string) bool { return files[k].Name != "" }) {
		return "来源未提供所选附件。"
	}
	if !t.processVideo(i) {
		if n, _ := p.primaryCount(t, i); n != 1 {
			return prefix + "附件未能核对，请重试。"
		}
	}
	return ""
}

func (p locations) finishItem(ctx context.Context, t task, i int, v *view, report func(view)) bool {
	return p.finalizeOutput(ctx, t, i, v, report)
}
