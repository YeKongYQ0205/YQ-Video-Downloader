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
	dir := p.readyDir(t, i)
	name, ext := filepath.Base(path), filepath.Ext(path)
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Dir(path), dir) || (t.Naming != "" && name != "media"+ext) || !validOutputName(name) ||
		p.ownedParts(t.ID) != nil || storagePath(dir) != nil || p.prepareRoot(p.out(t)) != nil {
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
	if expectedMillis > 0 && !sample.matchesPlayback(expectedMillis, wantAudio || t.Mode == "audio") {
		return reject(errMediaInvalid)
	}
	if t.Mode == "audio" {
		if !strings.EqualFold(ext, ".m4a") || !sample.audioOnly(0) {
			return reject(errAudioMissing)
		}
	} else {
		var audio bool
		height, codec, audio = sample.tracks()
		audioFile := strings.EqualFold(ext, ".mp3") || strings.EqualFold(ext, ".m4a")
		if !audioFile && height == 0 || (audioFile || wantAudio) && !audio {
			return reject(errMediaInvalid)
		}
	}
	if expected != "" && expected != codec {
		return reject(errCodecChanged)
	}
	if t.Naming != "" {
		name = t.stem(i, height, codec) + ext
	}
	dst := filepath.Join(p.out(t), name)
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return errOutputConflict
	}
	if err := dyPublish(ctx, path, dst); err != nil {
		return err
	}
	if err := p.recordMedia(t, i, dst, height, codec, sample.audioSummary()); err != nil {
		return err
	}
	if !t.stageMedia(i) && !strings.EqualFold(filepath.VolumeName(path), filepath.VolumeName(dst)) {
		// 默认命名的跨盘暂存只占用本项传输时的空间。其余留在原有的批次清理流程中。
		_ = os.Remove(path)
	}
	return nil
}
