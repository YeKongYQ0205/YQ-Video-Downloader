package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 自定义命名只接收本项独占目录内的固定文件名。最终名称由本机生成，不透传模板或页面字段。
func (p locations) readyDir(t task, i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d", i+1), "ready")
}

// 只读取已下载的本地文件，限制为已知容器，避免把文本或播放清单当作可再次联网的输入。
func probeNaming(ctx context.Context, p locations, path string) (int, string) {
	demuxer := map[string]string{".mp4": "mov", ".m4v": "mov", ".mov": "mov", ".3gp": "mov", ".mkv": "matroska", ".webm": "matroska", ".ts": "mpegts", ".flv": "flv", ".avi": "avi", ".wmv": "asf", ".mpg": "mpeg", ".mpeg": "mpeg", ".ogv": "ogg"}[strings.ToLower(filepath.Ext(path))]
	return probeContainer(ctx, p, path, demuxer)
}
func probeContainer(ctx context.Context, p locations, path, demuxer string) (int, string) {
	if demuxer == "" {
		return 0, ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	data, err := dyTool(ctx, p, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-f", demuxer, "-show_entries", "stream=codec_type,codec_name,height", "-of", "json", path).Output()
	var probe struct {
		Streams []struct {
			Kind   string `json:"codec_type"`
			Codec  string `json:"codec_name"`
			Height int
		}
	}
	if err == nil && json.Unmarshal(data, &probe) == nil {
		for _, s := range probe.Streams {
			if s.Kind == "video" && s.Height > 0 && s.Height < 100000 {
				return s.Height, codecLabel(s.Codec)
			}
		}
	}
	return 0, ""
}

func (p locations) finishNamed(ctx context.Context, t task, i int, path string) error {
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
	if t.Mode == "audio" {
		if !strings.EqualFold(ext, ".m4a") || !validAudio(ctx, p, path, 0) {
			return errAudioMissing
		}
	} else {
		height, codec = probeNaming(ctx, p, path)
	}
	if expected != "" && expected != codec {
		return errCodecChanged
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
	return p.recordMedia(t, i, dst, height, codec)
}
