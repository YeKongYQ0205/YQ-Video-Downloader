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

const maxAssets = 12

func (p locations) missingAssets(t task, i int, files sidecarFiles, kinds []string) ([]string, error) {
	var missing []string
	for _, k := range kinds {
		f, ok := files[k]
		if !ok {
			missing = append(missing, k)
			continue
		}
		if f.Unavailable {
			continue
		}
		if f.Staged != (t.internalAsset(k) && !t.album(i)) {
			return nil, errOutputConflict
		}
		dir := p.itemDir(t, i)
		if f.Staged {
			dir = p.materialPath(i)
		}
		actual, err := sidecarInfo(dir, k, f.Name)
		if os.IsNotExist(err) {
			missing = append(missing, k)
			continue
		}
		if err != nil {
			return nil, err
		}
		if !f.matches(actual) {
			return nil, errOutputConflict
		}
	}
	return missing, nil
}

func (p locations) assetDir(t task, i int, k string) string {
	if t.internalAsset(k) && !t.album(i) {
		return p.materialPath(i)
	}
	return p.itemDir(t, i)
}

// 同一次请求的字幕和弹幕复用分集信息。只把勾选的独立文件发布到目标目录。
func fetchExportAssets(ctx context.Context, p locations, t task, i int, stem string, needed []string, record func(string, string) error) string {
	if len(needed) > maxAssets || slices.ContainsFunc(needed, func(k string) bool { return attachmentLabel(k) == "" }) {
		return "附件选项无效。"
	}
	ctx = withAttachmentCache(ctx, needed)
	var raw, private, dm, problems []string
	for _, k := range needed {
		switch {
		case isDanmaku(k):
			dm = append(dm, strings.TrimPrefix(k, "danmaku-"))
		case k == "chapters":
		case t.internalAsset(k) && !t.album(i):
			private = append(private, k)
		default:
			raw = append(raw, k)
		}
	}
	if len(private) > 0 || slices.Contains(needed, "chapters") || t.embedComments(i) {
		if _, err := p.makeMaterials(t, i); err != nil {
			return attachmentWriteFailure
		}
	}
	for j, keys := range [][]string{raw, private} {
		if len(keys) == 0 {
			continue
		}
		job := t
		if j == 1 {
			job.materialDir = p.materialPath(i)
		}
		if msg := fetchAttachments(ctx, p, job, i, stem, keys, record); msg != "" {
			problems = append(problems, msg)
		}
	}
	emit := func(k, name string, data []byte, msg string) {
		if msg == "未提供。" && t.OutputVersion > 0 && t.attachmentFor == nil {
			if record(k, "") == nil {
				return
			}
			msg = attachmentWriteFailure
		}
		if msg == "" {
			job := t
			dir := p.assetDir(t, i, k)
			if t.internalAsset(k) {
				job.materialDir = dir
			}
			msg = saveAttachmentIn(ctx, p, job, dir, name, data)
			if msg == "" && record(k, name) != nil {
				msg = "已保存，但无法写入进度。"
			}
		}
		if msg != "" {
			problems = append(problems, attachmentLabel(k)+msg)
		}
	}
	if len(dm) > 0 {
		data, msg := fetchDanmaku(ctx, p, t.target(i), dm, t.durationMS)
		for _, f := range dm {
			emit("danmaku-"+f, stem+".danmaku."+f, data[f], msg)
		}
	}
	if slices.Contains(needed, "chapters") {
		chapters, msg := fetchChapters(ctx, p, t.target(i), t.durationMS)
		data, err := json.Marshal(chapters)
		if err != nil || len(data) > attachmentTextLimit {
			msg = "章节信息过大。"
		}
		emit("chapters", "chapters.json", data, msg)
	}
	return strings.Join(problems, "")
}

func (p locations) finalizeOutput(ctx context.Context, t task, i int, v *view, report func(view)) bool {
	v.Partial = false
	if t.processVideo(i) || t.hasComments(i) {
		if media := p.verifiedMedia(t, i); len(media) == 1 {
			src := filepath.Join(p.mediaDir(t, i, media[0]), media[0].Name)
			t.durationMS = exportMS(sampleMedia(ctx, p, src, mediaDemuxer(src)).Format.Duration)
		}
	}
	msg := p.saveExtras(ctx, t, i, v, report)
	if ctx.Err() != nil {
		// 发布完成与暂停/移除可能同时到达，仅完整回执可以赢得竞争。
		v.Completed = p.completeCount(t, i)
		return v.Completed > 0 && v.Completed >= v.Total
	}
	if t.processVideo(i) {
		v.Status, v.Message = "merging", "正在核对并封装媒体"
		report(*v)
		if err := p.finishVideo(ctx, t, i, msg != ""); err != nil {
			if mediaProbeError(err) || err == errExportCoverLimit {
				msg = err.Error()
			} else if code := storageReason(err); code != "output-unknown" {
				v.Issue = code
				msg = storageAdvice(code)
			} else {
				msg = "封装未完成，请检查格式和磁盘空间后重试。"
			}
		}
	}
	if ctx.Err() != nil {
		// 发布完成与暂停/移除可能同时到达，仅完整回执可以赢得竞争。
		v.Completed = p.completeCount(t, i)
		return v.Completed > 0 && v.Completed >= v.Total
	}
	if !t.album(i) {
		p.sealMedia(ctx, t, i, v.actualFormat)
	}
	if t.ExtraAudio {
		if media := p.verifiedMedia(t, i); len(media) == 1 && !media[0].Staged {
			v.Status, v.Message = "merging", "正在保存独立音频"
			report(*v)
			unavailable, err := p.finishExtraAudio(ctx, t, i, media[0])
			if err != nil {
				msg += "视频已保存，独立音频未完成。"
				if mediaProbeError(err) {
					msg += err.Error()
				} else if code := storageReason(err); code != "output-unknown" {
					v.Issue = code
					msg += storageAdvice(code)
				} else {
					msg += "请检查同名文件和保存空间后重试。"
				}
			} else if unavailable {
				v.Warning += silentWarning(i)
			}
		}
	}
	if msg != "" {
		if t.OutputVersion > 0 && t.Mode != "extras" && !t.album(i) {
			if media := p.verifiedMedia(t, i); len(media) == 1 && !media[0].Staged {
				v.Partial = true
				msg = "部分完成 · " + msg
			}
		}
		v.Message, v.Completed = msg, 0
		return false
	}
	v.Completed = p.completeCount(t, i)
	v.Message = ""
	if v.Completed == 0 {
		v.Message = outputMissing
		return false
	}
	v.Warning += p.missingAttachmentWarning(t, i)
	return true
}

func silentWarning(i int) string {
	return fmt.Sprintf("第 %d 项原片没有音轨，已保留视频，无法生成独立音频。", i+1)
}

func (p locations) missingAttachmentWarning(t task, i int) string {
	if t.OutputVersion > 0 && t.wantsExtras() {
		files, _ := p.readSidecars(i)
		var absent []string
		for _, k := range t.extras(i) {
			if files[k].Unavailable {
				absent = append(absent, attachmentLabel(k))
			}
		}
		if len(absent) > 0 {
			return fmt.Sprintf("第 %d 项来源未提供%s。", i+1, strings.Join(absent, "、"))
		}
	}
	return ""
}

// 已完成项不会再进入下载工作协程。断点恢复时从原有回执还原提示。
func (p locations) restoredWarning(t task, i int) string {
	t = t.forItem(i)
	warning := ""
	if t.ExtraAudio {
		if f, err := p.readExtraAudio(t, i); err == nil && f.Unavailable {
			warning = silentWarning(i)
		}
	}
	return warning + p.missingAttachmentWarning(t, i)
}
