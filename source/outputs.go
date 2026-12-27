package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 每项有独立的文件清单，和下载器的 .ids 同存同清理。这里只记录批次目录中的
// 文件名和本地属性。不保存完整路径、临时播放地址或下载器提供的其他元数据。
type savedOutput struct {
	Staged      bool   `json:"staged,omitempty"`
	Processed   bool   `json:"processed,omitempty"`
	Unavailable bool   `json:"unavailable,omitempty"`
	Language    string `json:"language,omitempty"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Modified    int64  `json:"modified"`
	Height      int    `json:"height,omitempty"`
	Codec       string `json:"codec,omitempty"`
	Hash        string `json:"sha256,omitempty"`
	Audio       string `json:"audio,omitempty"`
	Stream      string `json:"stream,omitempty"`
	AudioID     string `json:"audioID,omitempty"`
}

// 画质和编码来自写入回执时的本机核验。查重时只需再比对文件属性。
func (f savedOutput) matches(actual savedOutput) bool {
	return f.Name == actual.Name && f.Size == actual.Size && f.Modified == actual.Modified
}

func (f savedOutput) validSpec() bool {
	return f.Height >= 0 && f.Height < 100000 && codecLabel(f.Codec) == f.Codec &&
		(f.Hash == "" || validTrackDigest(f.Hash)) && (f.Stream == "" || validTrackDigest(f.Stream)) &&
		(f.AudioID == "" || formatToken.MatchString(f.AudioID)) && len(f.Audio) <= 128
}

const outputMissing = "未能核对本项成品。请检查保存位置后重试。"
const outputConflict = "同名文件已变化、为空或无法核对来源。请先移走或改名，再重试。"
const maxOutputBytes = 4 << 20 // up to 1,000 media files in a legacy playlist

var errOutputConflict = errors.New(outputConflict)

// 直链识别、回执和本地探测共用容器清单。播放列表可以是输入，不能当作本地成品。
// 音频和 TS 分片也可保存，但不能按普通视频文件估算大小。
var mediaTypes = map[string]struct {
	demuxer string
	video   bool
}{
	".mp4": {"mov", true}, ".m4v": {"mov", true}, ".mov": {"mov", true}, ".3gp": {"mov", true},
	".mkv": {"matroska", true}, ".webm": {"matroska", true}, ".mpg": {"mpeg", true}, ".mpeg": {"mpeg", true},
	".flv": {"flv", true}, ".avi": {"avi", true}, ".wmv": {"asf", true}, ".ogv": {"ogg", true},
	".flac": {"flac", false}, ".wav": {"wav", false}, ".opus": {"ogg", false}, ".ogg": {"ogg", false}, ".mka": {"matroska", false}, ".aac": {"aac", false}, ".ac3": {"ac3", false}, ".eac3": {"eac3", false},
	".m4a": {"mov", false}, ".mp3": {"mp3", false}, ".ts": {"mpegts", false},
}

func videoFile(ext string) bool  { return mediaTypes[ext].video }
func savedMedia(ext string) bool { return mediaTypes[ext].demuxer != "" }
func audioFile(ext string) bool  { return savedMedia(ext) && !videoFile(ext) && ext != ".ts" }

func mediaDemuxer(path string) string {
	return mediaTypes[strings.ToLower(filepath.Ext(path))].demuxer
}

// 下载器的“不覆盖”也会报告被跳过的原有同名文件。启动前只扫描一次目录，
// 已存在而又没有本项清单的文件不能被认作这一轮刚写入的成品。
func (p locations) existingMedia(t task) (map[string]bool, error) {
	entries, err := os.ReadDir(p.out(t))
	if err != nil {
		return nil, err
	}
	files := make(map[string]bool)
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if savedMedia(filepath.Ext(name)) {
			files[name] = true
		}
	}
	return files, nil
}

func (p locations) receipt(i int) string {
	return filepath.Join(p.parts(), fmt.Sprintf("%02d.files.json", i+1))
}

func singleFileName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\:\x00")
}

func validOutputName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	return singleFileName(name) && (base == "" || filepath.IsLocal(strings.TrimSpace(base))) && !strings.ContainsAny(name, invalidFilename) && !strings.ContainsFunc(name, func(r rune) bool { return r < 32 }) && pathUnits(name) <= 255 && savedMedia(strings.ToLower(filepath.Ext(name)))
}

func outputInfo(dir, name string) (savedOutput, error) {
	if !validOutputName(name) {
		return savedOutput{}, errors.New(outputMissing)
	}
	return regularFileInfo(dir, name)
}

// 主文件和附件分别核验名称和目录，再统一核对文件类型、大小和修改时间。
func regularFileInfo(dir, name string) (savedOutput, error) {
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return savedOutput{}, err
	}
	if !info.Mode().IsRegular() || storageLink(info) || info.Size() == 0 {
		return savedOutput{}, errOutputConflict
	}
	return savedOutput{Name: name, Size: info.Size(), Modified: info.ModTime().UnixNano()}, nil
}

func (p locations) readOutputs(t task, i int) ([]savedOutput, error) {
	raw, err := readStateBytes(p.receipt(i), maxOutputBytes, nil)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	limit := maxExpandedLinks
	if len(t.Selection) != 0 {
		limit = 1
	}
	out, err := decodeStateList[savedOutput](raw, limit)
	if err != nil || len(out) == 0 {
		return nil, errors.New(outputMissing)
	}
	for _, file := range out {
		if !validOutputName(file.Name) || !file.validSpec() || file.Staged && !t.processVideo(i) {
			return nil, errors.New(outputMissing)
		}
	}
	return out, nil
}

// 只接收下载器最终移动后的实际文件路径。旧版整批输入可能对应多个文件。
func (p locations) recordMedia(t task, i int, path string, height int, codec, audio string) error {
	dir := p.out(t)
	if i < 0 || i >= len(t.URLs) || !filepath.IsAbs(path) || !strings.EqualFold(filepath.Dir(path), dir) ||
		p.ownedParts(t.ID) != nil || p.checkDestination(t) != nil {
		return errors.New(outputMissing)
	}
	file, err := outputInfo(dir, filepath.Base(path))
	if err != nil {
		return err
	}
	file.Height, file.Codec = height, codecLabel(codec)
	if t.Mode == "audio" || t.details(i).Audio == "" {
		file.Audio = audio
	}
	files, err := p.readOutputs(t, i)
	if err != nil {
		return err
	}
	for _, old := range files {
		if strings.EqualFold(old.Name, file.Name) {
			if !old.matches(file) {
				return errOutputConflict
			}
			return nil
		}
	}
	if t.existing[strings.ToLower(file.Name)] {
		return errOutputConflict
	}
	if len(files) >= maxExpandedLinks || (len(t.Selection) != 0 && len(files) != 0) {
		return errors.New(outputMissing)
	}
	return saveBoundedJSON(p.receipt(i), append(files, file), maxOutputBytes)
}

// 显式勾选的一项只对应一个文件。最终移动回执可能比 .ids 先落盘；
// 此时已有独立的成品证据。旧版整表输入可能一对多，仍需核对归档数量。
func matchesArchive(t task, files, entries int) bool {
	return files == entries || (len(t.Selection) > 0 && files == 1 && entries == 0)
}

// 文件名、长度、修改时间必须逐项一致。目录中的其他文件不能补足本项。
func (p locations) verifiedCount(t task, i int) int {
	if t.album(i) {
		if _, missing, err := p.albumFiles(t, i); err == nil && len(missing) == 0 {
			return 1
		}
		return 0
	}
	return len(p.verifiedMedia(t, i))
}

func (p locations) verifiedMedia(t task, i int) []savedOutput {
	files, _ := p.checkedMedia(t, i)
	return files
}

func (p locations) checkedMedia(t task, i int) ([]savedOutput, error) {
	files, err := p.readOutputs(t, i)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	count, err := readArchiveCount(p.archive(i))
	if err != nil || !matchesArchive(t, len(files), count) {
		return nil, err
	}
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		key := strings.ToLower(file.Name)
		dir := p.mediaDir(t, i, file)
		if file.Staged {
			if err := storagePath(dir); err != nil {
				return nil, err
			}
		}
		actual, err := outputInfo(dir, file.Name)
		if err != nil || !file.matches(actual) || seen[key] {
			return nil, err
		}
		seen[key] = true
	}
	return files, nil
}

// 过期归档会令下载器直接跳过链接。只隔离归属已核验的本项索引，不动成品、
// 分片或其他项目。缺失成品可以重新传输，同名内容被改动时先提示用户处理。
func (p locations) prepareOutput(t task, i int) error {
	if t.album(i) {
		_, _, err := p.albumFiles(t, i)
		return err
	}
	if p.ownedParts(t.ID) != nil {
		return errors.New(outputMissing)
	}
	archive := p.archive(i)
	count, err := readArchiveCount(archive)
	if err != nil {
		return err
	}
	files, err := p.readOutputs(t, i)
	if err != nil {
		return err
	}
	if count == 0 && len(files) == 0 {
		return nil
	}
	valid := matchesArchive(t, len(files), count)
	for _, file := range files {
		dir := p.mediaDir(t, i, file)
		if storagePath(dir) != nil {
			return errOutputConflict
		}
		got, err := outputInfo(dir, file.Name)
		if os.IsNotExist(err) {
			valid = false
			continue
		}
		if err != nil || !file.matches(got) {
			return errOutputConflict
		}
	}
	if valid {
		return nil
	}
	for _, path := range []string{archive, p.receipt(i)} {
		if err := stateFile(path); err != nil {
			return err
		}
		backup := fmt.Sprintf("%s.stale-%d", path, time.Now().UnixNano())
		if _, err := os.Lstat(backup); !os.IsNotExist(err) {
			return errors.New(outputMissing)
		}
		if err := os.Rename(path, backup); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// 早期桌面任务只有完成标记和归档。多项任务还须匹配原始序号，单项任务沿用原目录。
// 只用于恢复旧进度，不伪造回执，也不把旧文件纳入跨批次查重。
func (p locations) legacyCounts(t task) []int {
	counts := make([]int, len(t.URLs))
	dir := p.out(t)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return counts
	}
	for _, entry := range entries {
		i := 0
		if len(t.URLs) > 1 {
			prefix, _, found := strings.Cut(entry.Name(), " - ")
			link, err := strconv.Atoi(prefix)
			if !found || err != nil || link < 1 || link > len(t.URLs) || fmt.Sprintf("%02d", link) != prefix {
				continue
			}
			i = link - 1
		}
		if !t.Finished[i] {
			continue
		}
		if _, err := outputInfo(dir, entry.Name()); err == nil {
			counts[i]++
		}
	}
	return counts
}

// 恢复前与结算前都复核一次。成品丢失时必须同步撤销完成标记，才能真正补下。
func (p locations) verifyFinished(t *task) (int, bool) {
	n, changed, _ := p.checkedFinished(t)
	return n, changed
}

// 沿用第一次核验的错误。二次读取时短暂占用可能已经解除，不能把首次
// 读取失败的零计数误当成成品丢失，也不能在无法核对时清理回执。
func (p locations) checkedFinished(t *task) (count int, changed bool, problem error) {
	if !slices.Contains(t.Finished, true) {
		return 0, false, nil
	}
	if err := p.ownedParts(t.ID); err != nil {
		return 0, false, err
	}
	if err := p.checkDestination(*t); err != nil {
		return 0, false, err
	}
	var legacy []int
	for i, done := range t.Finished {
		if !done {
			continue
		}
		n, issue := p.checkedCount(*t, i)
		if n == 0 {
			if err := p.checkDestination(*t); err != nil {
				return 0, changed, err
			}
			var path *os.PathError
			if errors.Is(issue, errAssetReceipt) || errors.As(issue, &path) && !errors.Is(issue, os.ErrNotExist) {
				return 0, changed, issue
			}
			if t.Legacy {
				if _, err := os.Lstat(p.receipt(i)); os.IsNotExist(err) {
					if legacy == nil {
						legacy = p.legacyCounts(*t)
					}
					a, err := readArchiveCount(p.archive(i))
					if err != nil && errors.As(err, &path) && !errors.Is(err, os.ErrNotExist) {
						return 0, changed, err
					}
					if err == nil && a == legacy[i] && (len(t.Selection) == 0 || a == 1) {
						n = a
					}
				}
			}
		}
		if n == 0 {
			t.Finished[i] = false
			if i < len(t.Recorded) {
				t.Recorded[i] = false
			}
			t.setFailure(i, outputMissing)
			changed = true
		}
		count += n
	}
	return count, changed, nil
}
