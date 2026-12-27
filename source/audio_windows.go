//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

var errAudioMissing = errors.New("未找到可用的完整音轨，无法保存为 M4A。")
var errAudioVideoOptions = errors.New("来源仅有音频，无法应用视频编码或封装选项。请改选仅音频，或关闭视频处理后重试。")
var errCodecChanged = errors.New("没有符合所选编码的可用视频，请重新解析或选择其他编码。")

// 与 FFmpeg 的 0:a:0 一致，不能以其他可用轨道代替已选择的第一条。
func (sample mediaSample) firstAudio() sampledTrack {
	for _, track := range sample.Streams {
		if track.Type == "audio" {
			return track
		}
	}
	return sampledTrack{}
}

func (sample mediaSample) audioSummary() string {
	for _, audio := range sample.Streams {
		if audio.Type != "audio" {
			continue
		}
		if audio.Tags.Language == "und" {
			audio.Tags.Language = ""
		}
		rate, _ := strconv.Atoi(audio.Rate)
		return audioDescription(formatOption{AudioCodec: audio.Codec, AudioRate: (rate + 500) / 1000, Language: audio.Tags.Language})
	}
	return ""
}

// 旧回执可能只记了文件属性。补查仍只读取本地文件的第一条音轨。
func probeAudioSummary(ctx context.Context, p locations, path string) string {
	demux := mediaDemuxer(path)
	if demux == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := dyTool(ctx, p, "ffprobe", "-v", "error", "-protocol_whitelist", "file", "-f", demux, "-select_streams", "a:0", "-show_entries", "stream=codec_type,codec_name,bit_rate:stream_tags=language", "-of", "json", path)
	return readMediaSample(cmd).audioSummary()
}

// M4A 必须有实际音轨且没有视频轨。只读取本地 MOV/MP4，避免打开外部播放列表。
func (sample mediaSample) audioOnly(duration int64) bool {
	if !matchesDuration(sample.Format.Duration, duration) {
		return false
	}
	audio := false
	for _, st := range sample.Streams {
		if st.Type == "video" {
			return false
		}
		if st.Type == "audio" && st.decoded() {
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
	defer p.discardProductUnlessPending(i, output)
	if tmp.Close() != nil {
		return dyStorage
	}
	args := []string{"-nostdin", "-v", "error", "-y", "-protocol_whitelist", "file", "-f", "mov", "-i", path, "-map", "0:a:0", "-vn", "-map_metadata", "-1"}
	for _, enc := range [][]string{{"-c:a", "copy"}, {"-c:a", "aac", "-b:a", "192k"}} {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if dyTool(ctx, p, "ffmpeg", append(append(args, enc...), "-f", "ipod", output)...).Run() != nil {
			continue
		}
		sample := sampleMedia(ctx, p, output, "mov")
		if sample.probeErr != nil && sample.probeErr != errMediaInvalid {
			return sample.probeErr
		}
		if sample.audioOnly(plan.duration) {
			return p.publishDouyin(ctx, t, i, plan, output, "", sample)
		}
	}
	// 转换工具异常或临时输出校验失败，均不足以判定原始分片损坏。
	return errExportAudio
}
