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

// 每项单独存放原始视频和只参与内嵌的素材。它们从不作为用户的下载目录。
func (p locations) materialPath(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d", i+1), "materials")
}
func (p locations) makeMaterials(t task, i int) (string, error) {
	d := p.materialPath(i)
	if p.ownedParts(t.ID) != nil || storagePath(d) != nil || os.MkdirAll(d, 0700) != nil || storagePath(d) != nil {
		return "", errOutputConflict
	}
	return d, nil
}
func (p locations) mediaDir(t task, i int, f savedOutput) string {
	if f.Staged {
		return p.materialPath(i)
	}
	return p.out(t)
}
func (p locations) saveInput(ctx context.Context, t task, i int, src, name string, height int, codec, audio string) error {
	if !validOutputName(name) {
		return errOutputConflict
	}
	d, err := p.makeMaterials(t, i)
	if err != nil {
		return err
	}
	if err = dyPublish(ctx, src, filepath.Join(d, name)); err != nil {
		return err
	}
	f, err := outputInfo(d, name)
	if err != nil {
		return err
	}
	f.Height, f.Codec, f.Audio, f.Staged = height, codec, audio, true
	return saveBoundedJSON(p.receipt(i), []savedOutput{f}, maxOutputBytes)
}

// 只回收本次独占创建的文件。保存记录还在时保留源文件供跨盘续传。
func (p locations) reserveExport(i int, dir, pattern string, spec *exportSpec) (func(), error) {
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	spec.product = f
	original, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		f.Close()
		if current, e := os.Lstat(f.Name()); e == nil && !storageLink(current) && os.SameFile(original, current) && storagePath(dir) == nil {
			p.discardProductUnlessPending(i, f.Name())
		}
	}, nil
}

// 各来源都从选中的原始音轨直接导出，避免先转有损 M4A 再二次转码。
func (p locations) saveAudioAs(ctx context.Context, t task, i int, src, stem string, source mediaSample, expectedMS int64) error {
	if source.probeErr != nil {
		return source.probeErr
	}
	if !exportInputFile(src) {
		return errOutputConflict
	}
	duration := exportMS(source.Format.Duration)
	track := source.firstAudio()
	out, err := exportedAudio(t.AudioFormat, track.Codec)
	if err != nil || !track.decoded() || duration == 0 || expectedMS > 0 && (!matchesDuration(source.Format.Duration, expectedMS) || !track.matchesTimeline(expectedMS)) {
		return errExportAudio
	}
	if t.Mode == "audio" && t.Naming != "" {
		stem = t.stem(i, 0, out.codec)
	}
	name := stem + out.ext
	if !validOutputName(name) {
		return errOutputConflict
	}
	d, err := p.makeMaterials(t, i)
	if err != nil {
		return err
	}
	spec := exportSpec{Format: t.AudioFormat}
	cleanup, err := p.reserveExport(i, d, "audio-*"+out.ext, &spec)
	if err != nil {
		return err
	}
	defer cleanup()
	path := spec.product.Name()
	sample, err := exportAudio(ctx, p, src, path, spec, track, duration)
	if closeErr := spec.product.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return p.publishOutput(ctx, t, i, path, savedOutput{Name: name, Audio: sample.audioSummary()}, t.ExtraAudio)
}

func (p locations) exportRecipe(t task, i int, src string, files sidecarFiles) (exportSpec, error) {
	spec := exportSpec{Format: t.videoOutput(i)}
	if spec.Format == "" {
		spec.Format = "mp4"
		if !strings.EqualFold(filepath.Ext(src), ".mp4") {
			spec.Format = "mkv"
		}
	}
	asset := func(kind string) string {
		f := files[kind]
		if f.Name == "" || f.Unavailable {
			return ""
		}
		return filepath.Join(p.mediaDir(t, i, f), f.Name)
	}
	if path := asset("chapters"); t.chapterSource(i) && path != "" {
		raw, err := readStateBytes(path, attachmentTextLimit, nil)
		if err != nil || json.Unmarshal(raw, &spec.Chapters) != nil || len(spec.Chapters) == 0 {
			return spec, errMediaInvalid
		}
	}
	if !t.embed() {
		return spec, nil
	}
	if t.Cover {
		spec.Cover = asset("cover")
	}
	for _, key := range t.Subtitles {
		if path := asset(key); path != "" {
			lang := key
			if key == "auto" && files[key].Language != "" {
				lang = files[key].Language
			}
			title := subtitleLabels[lang]
			if title == "" {
				title = "字幕"
			}
			spec.Tracks = append(spec.Tracks, exportTrack{Path: path, Language: lang, Title: title})
		}
	}
	path := asset("danmaku-ass")
	if path == "" || !t.embedComments(i) {
		return spec, nil
	}
	data, err := readStateBytes(path, 16<<20, nil)
	if err != nil {
		return spec, err
	}
	singles := slices.Clone(spec.Tracks)
	spec.Tracks = append(spec.Tracks, exportTrack{Path: path, Language: "und", Title: "弹幕"})
	for j, tr := range singles {
		srt, err := readStateBytes(tr.Path, attachmentTextLimit, nil)
		if err != nil {
			return spec, err
		}
		combined, err := combineDanmakuASS(data, srt, t.durationMS)
		if err != nil {
			return spec, err
		}
		file := filepath.Join(p.materialPath(i), fmt.Sprintf("combined-%d.ass", j))
		if stateFile(file) != nil || saveStateBytes(file, combined) != nil {
			return spec, errOutputConflict
		}
		spec.Tracks = append(spec.Tracks, exportTrack{Path: file, Language: tr.Language, Title: tr.Title + "＋弹幕"})
	}
	return spec, nil
}

// 先持久化核验过的主文件。只有新成品安全落盘才切换回执。已交付原件不覆盖。
func (p locations) finishVideo(ctx context.Context, t task, i int, failed bool) error {
	leave, waitErr := t.pool.enterWork(ctx, t.ID)
	if waitErr != nil {
		return waitErr
	}
	defer leave()

	media := p.verifiedMedia(t, i)
	if len(media) != 1 {
		return errOutputConflict
	}
	f := media[0]
	if f.Processed || failed && !f.Staged {
		return nil
	}
	src := filepath.Join(p.mediaDir(t, i, f), f.Name)
	d, err := p.makeMaterials(t, i)
	if err != nil {
		return err
	}
	path, name := src, f.Name
	var exportErr error
	if !failed {
		files, e := p.readSidecars(i)
		if e != nil {
			return e
		}
		if missing, e := p.missingAssets(t, i, files, t.extras(i)); e != nil || len(missing) > 0 {
			return errOutputConflict
		}
		spec, e := p.exportRecipe(t, i, src, files)
		ext := "." + spec.Format
		if e == nil && (len(spec.Tracks) > 0 || len(spec.Chapters) > 0 || spec.Cover != "" || !strings.EqualFold(filepath.Ext(src), ext)) {
			cleanup, err := p.reserveExport(i, d, "export-*"+ext, &spec)
			if err != nil {
				return err
			}
			defer cleanup()
			out := spec.product.Name()
			e = exportLocalMedia(ctx, p, src, out, spec)
			if closeErr := spec.product.Close(); e == nil {
				e = closeErr
			}
			if e == nil {
				path = out
				name = strings.TrimSuffix(name, filepath.Ext(name)) + ext
			}
		}
		if e != nil {
			if mediaProbeError(e) {
				return e
			}
			exportErr = errors.New("内嵌或封装失败，请核对格式和磁盘空间后重试。")
			if e == errExportCoverLimit {
				exportErr = e
			}
			if !f.Staged {
				return exportErr
			}
		} else if !f.Staged && path != src && strings.EqualFold(name, f.Name) {
			name = strings.TrimSuffix(name, ext) + " (已补齐)" + ext
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !validOutputName(name) {
		return errOutputConflict
	}
	next := f
	next.Staged, next.Name, next.Processed = false, name, !failed && exportErr == nil
	if path != filepath.Join(p.out(t), name) {
		if err := p.publishMedia(ctx, t, i, path, next); err != nil {
			return err
		}
	} else {
		if err := p.checkDestination(t); err != nil {
			return err
		}
		if err := saveBoundedJSON(p.receipt(i), []savedOutput{next}, maxOutputBytes); err != nil {
			return errProgressWrite
		}
	}
	return exportErr
}

func (e *historyEntry) captureMediaOptions(t task, i int) {
	if !t.album(i) {
		e.MediaOptions = t.MediaOptions
	}
	e.Cover = e.Extras["cover"].Name != ""
	e.Chapters = e.Extras["chapters"].Name != ""
	e.AutoLanguage = e.Extras["auto"].Language
	e.Danmaku = nil
	if t.hasComments(i) {
		for _, k := range t.Danmaku {
			if e.Extras["danmaku-"+k].Name != "" || t.embedComments(i) && e.Extras["danmaku-ass"].Name != "" {
				e.Danmaku = append(e.Danmaku, k)
			}
		}
	}
	if len(e.Danmaku) == 0 {
		e.DanmakuExternal = false
	}
	for _, k := range t.Subtitles {
		if e.Extras[k].Name != "" {
			e.Subtitles = append(e.Subtitles, k)
		}
	}
	for k, f := range e.Extras {
		if f.Staged || f.Unavailable {
			delete(e.Extras, k)
		}
	}
}
