//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var errAudioMissing = errors.New("未找到可用的完整音轨，无法保存为 M4A。")
var errCodecChanged = errors.New("没有符合所选编码的可用视频，请重新解析或选择其他编码。")

// M4A 必须有实际音轨且没有视频轨。只读取本地 MOV/MP4，避免打开外部播放列表。
func validAudio(ctx context.Context, p locations, path string, duration int64) bool {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := dyTool(ctx, p, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-f", "mov", "-show_entries", "stream=codec_type,codec_name,channels:format=duration", "-of", "json", path).Output()
	var data struct {
		Streams []struct {
			Type     string `json:"codec_type"`
			Codec    string `json:"codec_name"`
			Channels int
		}
		Format struct{ Duration string }
	}
	if err != nil || json.Unmarshal(out, &data) != nil {
		return false
	}
	secs, err := strconv.ParseFloat(data.Format.Duration, 64)
	if err != nil || !(secs > 0) || math.IsInf(secs, 0) {
		return false
	}
	if duration > 0 && math.Abs(secs-float64(duration)/1000) > max(0.5, min(2, secs*0.015)) {
		return false
	}
	audio := false
	for _, st := range data.Streams {
		if st.Type == "video" {
			return false
		}
		if st.Type == "audio" && st.Channels > 0 && st.Codec != "" {
			audio = true
		}
	}
	return audio
}

// 抖音分轨只传输配对音频，混流文件从本地提取。AAC 优先直接封装。
func dyFinishAudio(ctx context.Context, p locations, t task, i int, plan douyinPlan, path string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "voice-*.m4a")
	if err != nil {
		return dyStorage
	}
	output := tmp.Name()
	defer os.Remove(output)
	if tmp.Close() != nil {
		return dyStorage
	}
	args := []string{"-nostdin", "-v", "error", "-y", "-protocol_whitelist", "file", "-f", "mov", "-i", path, "-map", "0:a:0", "-vn", "-map_metadata", "-1"}
	for _, enc := range [][]string{{"-c:a", "copy"}, {"-c:a", "aac", "-b:a", "192k"}} {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if dyTool(ctx, p, "ffmpeg", append(append(args, enc...), "-f", "ipod", output)...).Run() == nil && validAudio(ctx, p, output, plan.duration) {
			name := strings.TrimSuffix(dyName(t, i, plan), ".mp4") + ".m4a"
			dst := filepath.Join(p.out(t), name)
			if err := dyPublish(ctx, output, dst); err != nil {
				return err
			}
			if err := p.recordOutput(t, i, dst); err != nil {
				return dyStorage
			}
			if os.WriteFile(p.archive(i), []byte("douyin "+plan.id+"\n"), 0600) != nil {
				return dyStorage
			}
			return nil
		}
	}
	return errAudioMissing
}
