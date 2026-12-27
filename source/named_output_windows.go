package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// 跨盘复制、格式核验与自定义命名都使用本项独占的暂存目录。
// 自定义命名只接收固定文件名。最终名称由本机生成，不透传模板或页面字段。
func (p locations) readyDir(t task, i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d", i+1), "ready")
}

// 实际画质可能到落盘才确定。只有同批另一项的成品（或旧版独立音频
// 撞到本项主文件）有完整回执且内容未变，才允许给新文件补一个序号。
// 不根据同名、同大小或文件存在与否认领目录中的未知文件。
func (p locations) batchConflictName(ctx context.Context, t task, i int, name string, extra bool) string {
	if (!extra && (t.Naming == "" || len(t.URLs) < 2)) || p.checkDestination(t) != nil {
		return ""
	}
	for j := range t.URLs {
		if j == i && !extra || j != i && t.Naming == "" || t.removed(j) {
			continue
		}
		other := t.forItem(j)
		files, err := p.readOutputs(other, j)
		if err != nil {
			continue
		}
		if j != i && other.ExtraAudio {
			if f, err := p.readExtraAudio(other, j); err == nil && f.Name != "" {
				files = append(files, f)
			}
		}
		for _, f := range files {
			if f.Staged || f.Hash == "" || !strings.EqualFold(f.Name, name) {
				continue
			}
			hash, err := mediaDigest(ctx, p.out(t), f)
			if err != nil || hash != f.Hash {
				return ""
			}
			ext := filepath.Ext(name)
			suffix := fmt.Sprintf(" (第%d项)", i+1)
			if j == i {
				suffix = " (独立音频)"
			}
			alt := shorten(strings.TrimSuffix(name, ext), maxStemRunes-len([]rune(suffix))) + suffix + ext
			if !validOutputName(alt) || t.existing[strings.ToLower(alt)] {
				return ""
			}
			if _, err := os.Lstat(filepath.Join(p.out(t), alt)); os.IsNotExist(err) {
				return alt
			}
			return ""
		}
	}
	return ""
}

func (sample mediaSample) tracks() (int, string, bool) {
	var height int
	var codec string
	var audio bool
	for _, s := range sample.Streams {
		if !s.decoded() {
			continue
		}
		if s.Type == "video" && height == 0 {
			height, codec = s.Height, codecLabel(s.Codec)
		}
		audio = audio || s.Type == "audio"
	}
	return height, codec, audio
}

func (p locations) finishNamed(ctx context.Context, t task, i int, path string, wantAudio bool, expectedMillis int64) error {
	leave, waitErr := t.pool.enterWork(ctx, t.ID)
	if waitErr != nil {
		return waitErr
	}
	defer leave()
	dir := p.readyDir(t, i)
	name, ext := filepath.Base(path), filepath.Ext(path)
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Dir(path), dir) || (t.Naming != "" && name != "media"+ext) || !validOutputName(name) ||
		p.ownedParts(t.ID) != nil || storagePath(dir) != nil {
		return errors.New(outputMissing)
	}
	if _, err := outputInfo(dir, name); err != nil {
		return err
	}
	height, codec := 0, ""
	expected := t.expectedCodec(i)
	reject := func(reason error) error {
		if err := isolateInvalidMedia(ctx, path); err != nil {
			return err
		}
		return reason
	}
	sample := sampleMedia(ctx, p, path, mediaDemuxer(path))
	if sample.probeErr != nil {
		if errors.Is(sample.probeErr, errMediaInvalid) {
			return reject(errMediaInvalid)
		}
		return sample.probeErr
	}
	if expectedMillis > 0 && !sample.matchesPlayback(expectedMillis, wantAudio || t.Mode == "audio") {
		return reject(errMediaInvalid)
	}
	if t.Mode == "audio" {
		if t.customAudio() {
			stem := strings.TrimSuffix(name, ext)
			return p.saveAudioAs(ctx, t, i, path, stem, sample, expectedMillis)
		}
		if !strings.EqualFold(ext, ".m4a") || !sample.audioOnly(0) {
			return reject(errAudioMissing)
		}
	} else {
		var audio bool
		height, codec, audio = sample.tracks()
		isAudio := audioFile(strings.ToLower(ext))
		if !isAudio && height == 0 || (isAudio || wantAudio) && !audio {
			return reject(errMediaInvalid)
		}
		if isAudio && height == 0 && (expected != "" || t.processVideo(i)) {
			return errAudioVideoOptions
		}
	}
	if expected != "" && expected != codec {
		return reject(errCodecChanged)
	}
	if t.Naming != "" {
		nameCodec := codec
		if t.Mode == "audio" {
			nameCodec = sample.firstAudio().Codec
		}
		name = t.stem(i, height, nameCodec) + ext
	}
	if t.processVideo(i) {
		return p.saveInput(ctx, t, i, path, name, height, codec, sample.audioSummary())
	}
	dst := filepath.Join(p.out(t), name)
	file := savedOutput{Name: name, Height: height, Codec: codecLabel(codec), Audio: sample.audioSummary()}
	if err := p.publishMedia(ctx, t, i, path, file); err != nil {
		return err
	}
	if !t.stageMedia(i) && !strings.EqualFold(filepath.VolumeName(path), filepath.VolumeName(dst)) {
		// 默认命名的跨盘暂存只占用本项传输时的空间。其余留在原有的批次清理流程中。
		_ = os.Remove(path)
	}
	return nil
}
