package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// The muxer has already written a seekable file. Verify decoded frames
// before publishing it under its final name or registering a receipt.
func (s *liveCapture) seal(parent context.Context, src string) string {
	dir := s.state.Folder
	if storagePath(dir) != nil || stateFile(src) != nil {
		return liveWriteFailure
	}
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	meta := sampleMedia(ctx, s.paths, src, "matroska")
	var edge int
	var audio, codec string
	for _, stream := range meta.Streams {
		if !stream.decoded() {
			continue
		}
		if stream.Type == "video" && stream.Width > 0 && stream.Height > 0 && max(stream.Width, stream.Height) <= 16384 && slices.Contains([]string{"vp8", "vp9", "av1", "h264", "hevc"}, stream.Codec) {
			edge = min(stream.Width, stream.Height)
			s.state.Format = fmt.Sprintf("%d × %d", stream.Width, stream.Height)
			codec = codecLabel(stream.Codec)
		}
		if stream.Type == "audio" {
			audio = audioLabel(stream.Codec)
		}
	}
	if edge == 0 {
		return liveCheckFailure
	}
	name := fmt.Sprintf("%s直播 %s - %04d.mkv", s.room.platform, s.room.id, s.parts)
	if storagePath(dir) != nil || dyPublish(ctx, src, filepath.Join(dir, name)) != nil {
		return liveWriteFailure
	}
	info, err := outputInfo(dir, name)
	if err != nil {
		return liveCheckFailure
	}
	s.state.Completed++
	if seconds, err := strconv.ParseFloat(meta.Format.Duration, 64); err == nil && seconds > 0 && seconds <= 86400 {
		s.saved += time.Duration(seconds * float64(time.Second))
	}
	info.Height, info.Codec, info.Audio = edge, codec, audio
	if audio == "" {
		s.warning = " 有分段未检测到音轨。"
	}
	info.Hash, _ = mediaDigest(ctx, dir, info)
	receipt := sha256.Sum256([]byte(s.job.ID + "/" + name))
	e := historyEntry{ID: s.job.ID, Root: s.job.Root, Key: s.job.historyKey(0), Mode: "live", File: info,
		CompletedAt: time.Now().UnixMilli(), Receipt: fmt.Sprintf("%x", receipt),
		Details: mediaDetails{Page: s.job.URLs[0], Platform: s.room.platform, Title: fmt.Sprintf("%s · 第 %d 段", s.state.Title, s.parts), Author: s.state.Author, Audio: audio}}
	e.Details = e.Details.forHistory(e.Details.Page)
	e.Volume, _ = diskNumber(dir)
	if info.Hash == "" {
		s.warning = " 分段已保存，但未能完成文件摘要校验。"
	}
	// A live recording can be the first action on a fresh profile, before
	// a regular batch or folder preference has created the state directory.
	if s.paths.checkStateRoot() != nil || os.MkdirAll(s.paths.stateRoot(), 0700) != nil || s.paths.history().add([]historyEntry{e}) != nil {
		s.warning = " 文件已保存，但未能写入全部历史记录。"
	}
	return ""
}
