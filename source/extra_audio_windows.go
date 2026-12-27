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

// One archive entry still denotes one selected item. The optional audio
// receipt must survive a retry without replacing the video receipt.
func (p locations) audioReceipt(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.audio.files.json", i+1))
}

func (t task) validExtraAudio(f savedOutput) bool {
	if !t.ExtraAudio || t.Mode != "" || f.Staged || f.Unavailable || f.Processed || f.Height != 0 || f.Codec != "" || !validOutputName(f.Name) || !f.validSpec() {
		return false
	}
	ext := strings.ToLower(filepath.Ext(f.Name))
	if t.AudioFormat == "original" {
		return slices.Contains([]string{".m4a", ".opus", ".ogg", ".mka", ".mp3", ".wav", ".flac"}, ext)
	}
	return ext == "."+t.AudioFormat
}

func (p locations) readExtraAudio(t task, i int) (savedOutput, error) {
	var f savedOutput
	raw, err := readStateBytes(p.audioReceipt(i), sidecarBytes, nil)
	if os.IsNotExist(err) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if json.Unmarshal(raw, &f) != nil {
		return savedOutput{}, errOutputConflict
	}
	if f.Unavailable {
		files, err := p.readOutputs(t, i)
		if err != nil {
			return savedOutput{}, err
		}
		if len(files) != 1 || f != silentSource(files[0]) {
			return savedOutput{}, nil
		}
		return f, nil
	}
	if !t.validExtraAudio(f) || !validTrackDigest(f.Hash) || f.Size <= 0 {
		return savedOutput{}, errOutputConflict
	}
	actual, err := outputInfo(p.out(t), f.Name)
	if os.IsNotExist(err) {
		return savedOutput{}, nil
	}
	if err != nil {
		return savedOutput{}, err
	}
	if !f.matches(actual) {
		return savedOutput{}, errOutputConflict
	}
	return f, nil
}

// Recheck silence when a missing video is acquired again from its source.
func silentSource(video savedOutput) savedOutput {
	return savedOutput{Unavailable: true, Hash: video.Hash, Size: video.Size, Modified: video.Modified}
}

// Reuse the chosen audio track from the verified local video. Never start a
// second network transfer or replace the video if the audio export fails.
func (p locations) finishExtraAudio(ctx context.Context, t task, i int, video savedOutput) (bool, error) {
	prev, err := p.readExtraAudio(t, i)
	if err != nil || prev.Name != "" || prev.Unavailable {
		return prev.Unavailable, err
	}
	leave, err := t.pool.enterWork(ctx, t.ID)
	if err != nil {
		return false, err
	}
	defer leave()
	src := filepath.Join(p.out(t), video.Name)
	sample := sampleMedia(ctx, p, src, mediaDemuxer(src))
	if err = ctx.Err(); err != nil {
		return false, err
	}
	if sample.probeErr != nil {
		return false, sample.probeErr
	}
	height, _, audio := sample.tracks()
	if !audio {
		// A failed probe or damaged track isn't a verified silent source.
		if height == 0 || slices.ContainsFunc(sample.Streams, func(s sampledTrack) bool { return s.Type == "audio" }) {
			return false, errExportAudio
		}
		if saveBoundedJSON(p.audioReceipt(i), silentSource(video), sidecarBytes) != nil {
			return false, errProgressWrite
		}
		return true, nil
	}
	stem := strings.TrimSuffix(video.Name, filepath.Ext(video.Name))
	track := sample.firstAudio()
	out, exportErr := exportedAudio(t.AudioFormat, track.Codec)
	if exportErr == nil && strings.EqualFold(filepath.Ext(video.Name), out.ext) {
		// 单音轨文件已经是所选输出。用同一份经核对的本地成品登记独立音频，
		// 不启动第二次封装，也不让另一份未知同名文件充当成品。
		if height == 0 && len(sample.Streams) == 1 && track.decoded() && track.Codec == out.codec &&
			sample.audioOnly(0) && t.validExtraAudio(video) {
			hash, err := mediaDigest(ctx, p.out(t), video)
			if err != nil {
				return false, err
			}
			if video.Hash != "" && video.Hash != hash {
				return false, errOutputConflict
			}
			video.Hash = hash
			if saveBoundedJSON(p.audioReceipt(i), video, sidecarBytes) != nil {
				return false, errProgressWrite
			}
			return false, nil
		}
		// 同一容器内存在多轨、封面或不同编码时，仍要另存选中的音轨。
		stem += " (独立音频)"
	}
	return false, p.saveAudioAs(ctx, t, i, src, stem, sample, 0)
}

// Skip-video decisions can still need a different audio track. Only reuse
// an exact track match with a fresh digest check. Otherwise fetch audio
// through the ordinary audio-only path, including its permission checks.
func (p locations) audioFromHistory(ctx context.Context, t task, i int, v *view, report func(view)) (bool, error) {
	byKey, err := p.history().byKey("")
	if err != nil {
		return false, nil
	}
	for _, e := range byKey[t.historyKey(i)] {
		if e.Mode != "" || e.Details.Origin != t.details(i).Origin || e.Track != t.reuseVideoTrack || e.File.Hash == "" || conflictingSpec(e.AudioID, t.audioID(i)) {
			continue
		}
		if state, _ := e.fileState(); state != "saved" {
			continue
		}
		leave, err := t.pool.enterWork(ctx, t.ID)
		if err != nil {
			return true, err
		}
		defer leave()
		v.Status, v.Message = "merging", "正在核对已保存的视频并导出音频"
		report(*v)
		hash, err := mediaDigest(ctx, e.dir(), e.File)
		if err != nil || hash != e.File.Hash {
			v.Message = ""
			return false, nil
		}
		src := filepath.Join(e.dir(), e.File.Name)
		sample := sampleMedia(ctx, p, src, mediaDemuxer(src))
		if _, _, hasAudio := sample.tracks(); !hasAudio {
			v.Message = ""
			return false, nil
		}
		stem := strings.TrimSuffix(e.File.Name, filepath.Ext(e.File.Name))
		if t.Naming == "" && len(t.URLs) > 1 {
			stem = fmt.Sprintf("%02d - %s", i+1, shorten(stem, maxStemRunes))
		}
		v.Message = ""
		return true, p.saveAudioAs(ctx, t, i, src, stem, sample, 0)
	}
	return false, nil
}
