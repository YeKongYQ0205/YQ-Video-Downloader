package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// 与 line 配套的机器可读输出。用前缀区分开始、进度和移入目标目录，标题通过 JSON 编码以保留制表符。
const progress = "download:VB:P\t%(progress.status)s\t%(progress.downloaded_bytes)s\t%(progress.total_bytes)s\t%(progress.total_bytes_estimate)s\t%(progress.speed)s\t%(progress.eta)s"
const before = "before_dl:VB:B\t%(playlist_count)s\t%(n_entries)s\t%(title)j\t%(.{thumbnail,duration_string,protocol,ext})j"

// archiveCount 按非空行统计某一输入已归档的媒体条数，一个旧版列表输入可产生多个文件。
func archiveCount(path string) int {
	n, _ := readArchiveCount(path)
	return n
}

// A missing index is normal just after moving a selected file. A partial
// scan must never be treated as a valid index, even if its prefix matches.
func readArchiveCount(path string) (int, error) {
	if err := stateFile(path); err != nil {
		return 0, err
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	// A legacy input can have more entries than the current queue limit.
	// Bound the bytes read, including blank lines, not the old progress.
	info, err := f.Stat()
	if err != nil || !privateTransferHandle(f) || info.Size() > maxExpandedLinks*bufio.MaxScanTokenSize {
		return 0, errOutputConflict
	}
	n := 0
	input := &io.LimitedReader{R: f, N: info.Size() + 1}
	sc := bufio.NewScanner(input)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) != 0 {
			n++
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	if input.N != 1 {
		return 0, errOutputConflict
	}
	return n, nil
}

// num 统一处理下载器返回的小数、未知标记和异常大值。零表示当前没有可用的测量值。
func num(s string) int64 {
	f, e := strconv.ParseFloat(s, 64)
	if e != nil || math.IsNaN(f) || f <= 0 || f > 9e15 {
		return 0
	}
	return int64(f)
}

// title 从 JSON 字符串还原标题，格式错误时返回空串，交由界面使用备用标题。
func title(s string) string {
	var text string
	if json.Unmarshal([]byte(s), &text) != nil {
		return ""
	}
	return cleanTitle(text)
}

// cleanTitle 清理控制字符和不可见的格式字符。按 Unicode 码点截断，避免把中文的 UTF-8 字节拆开。
func cleanTitle(text string) string {
	text = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.In(c, unicode.Cf) {
			return ' '
		}
		return c
	}, text)
	return shorten(strings.TrimSpace(text), 120)
}

var errTemporaryDownload = errors.New("temporary download error")
var errRouteNetwork = fmt.Errorf("media route: %w", errTemporaryDownload)
var downloadHTTPStatus = regexp.MustCompile(`\bhttp(?: error| status(?: code)?)?[: ]+(\d{3})\b`)

// 工具的原始错误可能含路径或临时地址。提示和重试类型分别返回，文案变更不影响重试策略。
func reason(s, fallback string) string {
	message, _ := downloadFailure(s, fallback)
	return message
}

func downloadFailure(s, fallback string) (string, error) {
	s = errorURL.ReplaceAllString(strings.ToLower(s), "")
	has := func(v string) bool { return strings.Contains(s, v) }
	// Episode identifiers and read counts often include three-digit numbers.
	// Only an explicit HTTP status should decide whether another route is safe.
	status := ""
	if m := downloadHTTPStatus.FindStringSubmatch(s); m != nil {
		status = m[1]
	}
	switch {
	case has("no space"), has("disk full"):
		return "磁盘空间不足，请腾出空间再继续。", nil
	case has("permission denied"), has("read-only"), has("access is denied"):
		return "保存目录不可写，请检查文件夹权限。", nil
	case has("requested format is not available"):
		return "没有符合所选画质的视频格式。", nil
	case has("unsupported url"), has("not a valid url"):
		return "暂不支持此链接。请使用视频页、列表页或视频直链。", nil
	case status == "429", has("too many requests"), has("rate limit"), has("retry-after"):
		return "站点请求过于频繁，请稍后再试。", nil
	case has("captcha"), has("log in"), has("sign in"), status == "403", has("forbidden"), has("login"), has("private video"), status == "401", has("unauthorized"):
		return "站点限制了访问，请检查视频是否可公开打开。", nil
	case status == "404", status == "410", has("drm"):
		return "部分视频不可用，请检查原链接。", nil
	case status == "" && (has("timed out") || has("timeout") || transportFailure(s)):
		return "网络连接中断，请检查网络。", errDisconnected
	case has("network"), has("connection"), has("resolve"), status == "408", status == "500", status == "502", status == "503", status == "504":
		return "网络连接异常，请检查网络后继续。", errRouteNetwork
	case has("not found"), has("unavailable"):
		return "部分视频不可用，请检查原链接。", nil
	default:
		return fallback, errTemporaryDownload
	}
}

// validThumbnail 只接受长度受限的 HTTPS 地址，避免把超长内容塞进多项进度消息。
func validThumbnail(raw string) bool {
	return len(raw) <= 2048 && strings.HasPrefix(raw, "https://") && webURL(raw) != nil
}

// setPreview 解析下载前的展示信息。先清空旧值，再逐项校验，避免后一集沿用前一集的封面。
func setPreview(v *view, data string) {
	var meta struct {
		Thumbnail string
		Duration  string `json:"duration_string"`
		Protocol  string
		Ext       string
	}
	v.Thumbnail, v.Duration, v.Format = "", "", ""
	if json.Unmarshal([]byte(data), &meta) != nil {
		return
	}
	if validThumbnail(meta.Thumbnail) {
		v.Thumbnail = meta.Thumbnail
	}
	if len(meta.Duration) <= 12 && strings.Trim(meta.Duration, "0123456789:") == "" {
		v.Duration = meta.Duration
	}
	if strings.Contains(meta.Protocol, "m3u8") {
		v.Format = "M3U8"
	} else if len(meta.Ext) <= 6 && strings.Trim(meta.Ext, "abcdefghijklmnopqrstuvwxyz0123456789") == "" {
		v.Format = strings.ToUpper(meta.Ext)
	}
}

// line 消费一行工具输出，返回值告诉调用方是否需要推送状态。字段数不符时忽略整行。
func line(s string, v *view, p locations) bool {
	a := strings.Split(s, "\t")
	switch a[0] {
	// 新媒体开始传输时重置字节数和速度，兼容早期没有预览信息的四字段格式。
	case "VB:B":
		if len(a) != 4 && len(a) != 5 {
			return false
		}
		v.Status = "downloading"
		v.Title = title(a[3])
		if len(a) == 5 {
			setPreview(v, a[4])
		}
		v.Bytes, v.Size, v.Speed, v.ETA = 0, 0, 0, 0
		if v.Links == 1 {
			v.Total = int(max(num(a[1]), num(a[2])))
		}
		// 多项并发时只重读这一项的归档，整批累计由调度器按差值计算。
		if v.Link > 0 {
			v.Completed = archiveCount(p.archive(v.Link - 1))
		}
	// 优先使用已知总字节数，缺失时再采用工具的估算值。
	case "VB:P":
		if len(a) != 7 {
			return false
		}
		v.Status = "downloading"
		v.Bytes, v.Size = num(a[2]), num(a[3])
		if v.Size == 0 {
			v.Size = num(a[4])
		}
		v.Speed, v.ETA = num(a[5]), num(a[6])
		if a[1] != "finished" {
			return true
		}
		// 单条流传完还可能要下载音频、合并或移动成品，此时尚不能把整项记为成功。
		fallthrough
	case "VB:F":
		v.Status, v.Speed, v.ETA = "merging", 0, 0
	default:
		return false
	}
	return true
}

// downloadBase 统一设置输出模板、断点续传、合并策略与重试参数。
// 所有输出先在本项的暂存目录核验，再原子移入用户选定的目录。
func downloadBase(p locations, t task, i int) []string {
	name := "%(playlist_index&{} - |)s%(title).85s.%(ext)s"
	temp := p.parts()
	if len(t.URLs) > 1 {
		name = fmt.Sprintf("%02d - ", i+1) + name
		// 旧版串行任务的分片直接位于批次目录中，续传时不能改用新的分项子目录。
		if t.Concurrency != 0 {
			temp = filepath.Join(temp, fmt.Sprintf("%02d", i+1))
		}
	}
	// 并发视频越多，给每个视频的分片并发额度越少，单项最低仍有一个传输通道。
	fragments := t.pool.fragments(t.ID, max(1, 6/parallelism(t)))
	home := p.readyDir(t, i)
	if t.Naming != "" {
		name = "media.%(ext)s"
	}
	args := []string{"--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-simulate", "--no-abort-on-error",
		"--continue", "--no-overwrites", "--no-mtime", "--windows-filenames", "--abort-on-unavailable-fragments",
		"--color", "never", "--encoding", "utf-8", "--newline", "--progress", "--progress-delta", "0.5",
		"--progress-template", progress, "--print", before, "--print", "after_move:VB:F\t%(filepath)j",
		"--add-header", "Accept-Language: zh-CN,zh;q=0.9", "--merge-output-format", "mp4",
		"--concurrent-fragments", strconv.Itoa(fragments), "--fragment-retries", "8", "--retries", "5", "--extractor-retries", "3",
		"--socket-timeout", "24", "--retry-sleep", "2", "--download-archive", p.archive(i),
		"-P", "home:" + home, "-P", "temp:" + temp,
		"-o", name}
	if t.Mode == "audio" && !t.customAudio() {
		args = append(args, "--extract-audio", "--audio-format", "m4a", "--audio-quality", "192K")
	}
	return args
}

// downloadArgs 为通用链接组装命令，网址经标准输入发送。手动选择的有效格式优先于全局上限。
func downloadArgs(p locations, t task, i int) []string {
	args := append(downloadBase(p, t, i), "--batch-file", "-")
	if len(t.Selection) > 0 {
		args = append(args, entryArgs(t.Selection[i])...)
	}
	if i < len(t.FormatIDs) && validFormat(t.FormatIDs[i]) {
		return append(args, "-f", t.FormatIDs[i])
	}
	if t.Mode == "audio" {
		// 跳过解析时也先取最佳独立音轨，只有混流可用时再提取声音。
		return append(args, "-f", "ba/b")
	}
	return append(args, qualityArgs(t.Quality)...)
}

// qualityArgs 只处理两个固定的限高选项。选最高时让通用下载器自行挑选。
func qualityArgs(quality string) []string {
	if quality == "720" || quality == "1080" {
		// 独立视频轨和带音频的视频都要限高。问号保留无法预先确定高度的直链。
		filter := "[height<=?" + quality + "]"
		return []string{"-f", "bv*" + filter + "+ba/b" + filter}
	}
	return nil
}

var errDownloaderStart = errors.New("cannot start downloader")

// startDownloader 启动受控进程树。解析纯 JSON 列表时分离错误输出，
// 需要识别下载错误时才将标准错误合并进输出管道。
func (p locations) startDownloader(ctx context.Context, cmd *exec.Cmd, includeErrors bool) (io.Reader, func(), error) {
	cmd.Dir = p.bin
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if includeErrors {
		cmd.Stderr = cmd.Stdout
	}
	kill, err := startProcess(cmd)
	if err != nil {
		out.Close()
		return nil, nil, errors.Join(errDownloaderStart, err)
	}
	// 上下文取消和正常收尾都可能触发释放，使用同一个只执行一次的关闭函数。
	stop := sync.OnceFunc(kill)
	detach := context.AfterFunc(ctx, stop)
	return out, func() { detach(); stop() }, nil
}

// attempt 执行一个输入的一次尝试，负责写入参数、持续读取进度并等待子进程退出。
// 调用方根据返回错误和归档数量决定是否重试。
func attempt(ctx context.Context, p locations, t task, i int, v *view, report func(view)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if t.reuseVideoTrack != "" {
		if used, err := p.audioFromHistory(ctx, t, i, v, report); used {
			if err != nil {
				v.Message = "原视频已保留，导出独立音频失败。请检查格式、同名文件和磁盘空间后重试。"
			}
			return err
		}
	}
	if kind, _ := douyinTarget(t.URLs[i]); kind != "" {
		return douyinAttempt(ctx, p, t, i, v, report, http.DefaultTransport)
	}
	if t.directName(i) != "" {
		err := p.directAttempt(ctx, t, i, v, report)
		if !errors.Is(err, errUseExtractor) {
			return err
		}
	}
	// 通用模式写入已校验的原始网址，bilibili 模式写入这次核验后的媒体描述。
	// 两者都使用标准输入，避免把临时播放地址放进进程命令行。
	var routes []downloadCommand
	if biliTarget(t.URLs[i]) != "" {
		routes, v.Message = biliDownloads(ctx, p, t, i)
		if v.Message != "" {
			return errors.New(v.Message)
		}
	} else {
		args := downloadArgs(p, t, i)
		if t.Codec != "" && (i >= len(t.FormatIDs) || t.FormatIDs[i] == "") {
			// 未解析的通用页也要匹配编码，不能让下载器在相同高度任意改用另一条轨道。
			result := inspect(ctx, p, t.target(i), false, t.Quality)
			if len(result.rows) != 1 {
				noteConnection(ctx, result.issue)
				v.Message = result.warning
				if v.Message == "" {
					v.Message = errCodecChanged.Error()
				}
				return errors.New(v.Message)
			}
			row := result.rows[0].item
			choice := codecPreference(row.Options, t.Quality, t.Codec)
			if choice == 0 {
				// 直链通常没有完整格式表，成品移出临时目录前仍会核验真实编码。
				if !row.direct && row.Codec != t.Codec {
					v.Message = errCodecChanged.Error()
					return errCodecChanged
				}
			} else {
				frozen := t
				frozen.FormatIDs = make([]string, len(t.URLs))
				frozen.FormatIDs[i] = row.Options[choice-1].selector
				args = downloadArgs(p, frozen, i)
			}
		}
		routes = []downloadCommand{{args: args, payload: []byte(t.URLs[i] + "\n")}}
	}
	return runRoutes(ctx, routes, v, report, func(c downloadCommand) error {
		return runDownloadCommand(ctx, p, t, i, v, report, c)
	})
}

type downloadCommand struct {
	choice   formatOption
	duration int64 // Only set when the playback response confirms a duration.
	args     []string
	payload  []byte
	estimate sizeEstimate
	video    *biliRouteVideo
}

// 只有明确的传输故障触发下一条线路。权限、磁盘、成品校验、取消和未知错误均交回原调度器。
func runRoutes(ctx context.Context, routes []downloadCommand, v *view, report func(view), run func(downloadCommand) error) error {
	var err error
	for n, c := range routes {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n > 0 {
			v.Status, v.Bytes, v.Speed, v.ETA = "retrying", 0, 0, 0
			v.Message = fmt.Sprintf("网络异常，正在切换备用线路 %d/%d。", n, len(routes)-1)
			report(*v)
			v.Message = ""
			if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		err = run(c)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !errors.Is(err, errRouteNetwork) {
			return err
		}
	}
	return err
}

func runDownloadCommand(ctx context.Context, p locations, t task, i int, v *view, report func(view), c downloadCommand) error {
	v.actualFormat = c.choice
	v.planned = c.estimate.Bytes
	if c.estimate.Bytes > 0 || c.video != nil {
		for _, arg := range c.args {
			if dir, ok := strings.CutPrefix(arg, "temp:"); ok {
				if reason := p.transferBlock(t, i, dir, c.estimate); reason != "" {
					v.Message = reason
					return errors.New(reason)
				}
				if c.video != nil {
					report = c.video.observe(p, t, dir, report)
				}
				break
			}
		}
	}
	cmd := downloader(p, c.args)
	if t.pool != nil {
		closeMeter, err := meterDownloader(ctx, cmd, &t.pool.bandwidth)
		if err != nil {
			v.Message = "无法启动带宽控制，请检查临时目录权限和可用空间。"
			return err
		}
		defer closeMeter()
	}
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	pipe, shutdown, err := p.startDownloader(ctx, cmd, true)
	if err != nil {
		input.Close()
		if errors.Is(err, errDownloaderStart) {
			v.Message = "下载组件启动失败，请检查安装目录中的文件。"
		}
		return err
	}
	defer shutdown()
	// 写完立即关闭输入端，让读取整份 JSON 或批量网址的子进程收到文件结束信号。
	_, inputErr := input.Write(c.payload)
	_ = input.Close()
	sc := bufio.NewScanner(pipe)
	sc.Buffer(make([]byte, 8192), 1024*1024)
	var outputErr, retry error
	for sc.Scan() {
		s := sc.Text()
		// 即使此时恰好暂停，也记下已经移入保存目录的文件，重试时可再次核对。
		if raw, ok := strings.CutPrefix(s, "VB:F\t"); ok && outputErr == nil {
			var path string
			if json.Unmarshal([]byte(raw), &path) != nil {
				outputErr = errors.New(outputMissing)
			} else {
				wantAudio := t.audioID(i) != "" || strings.Contains(c.choice.selector, "+")
				outputErr = p.finishNamed(ctx, t, i, path, wantAudio, c.duration)
			}
		}
		// 取消后继续排空管道，但不再上报迟到的进度，以免覆盖暂停提示。
		if ctx.Err() != nil {
			continue
		}
		if strings.HasPrefix(s, "ERROR:") {
			v.Message, retry = downloadFailure(s, "部分视频未能下载，请检查链接或网络后重试。")
			unavailable := strings.Contains(strings.ToLower(s), "format is not available")
			if t.audioID(i) != "" && unavailable {
				v.Message, retry = "所选音轨或画质已不可用，请重新解析后再试。", nil
			} else if t.Mode == "audio" && (unavailable || strings.Contains(s, "Postprocessing:")) {
				v.Message, retry = errAudioMissing.Error(), nil
			} else if t.expectedCodec(i) != "" && unavailable {
				v.Message, retry = errCodecChanged.Error(), nil
			}
			continue
		}
		if line(s, v, p) {
			// 列表元数据可能仍报告整页总数。明确勾选的每行只对应一个目标，进度分母也应为一。
			if len(t.Selection) > 0 {
				v.Total = 1
			}
			report(*v)
		}
	}
	// 读取失败时先停止进程树，避免子进程继续等待无法消费的输出。
	if sc.Err() != nil {
		shutdown()
	}
	waitErr := cmd.Wait()
	if outputErr != nil {
		v.Message, retry = outputMissing, nil
		if mediaProbeError(outputErr) || errors.Is(outputErr, errExportAudio) || errors.Is(outputErr, errExportMux) || errors.Is(outputErr, errAudioMissing) || errors.Is(outputErr, errAudioVideoOptions) || errors.Is(outputErr, errCodecChanged) || errors.Is(outputErr, errMediaInvalid) {
			v.Message = outputErr.Error()
		}
		if errors.Is(outputErr, errOutputConflict) {
			v.Message = outputConflict
		}
	}
	return errors.Join(inputErr, sc.Err(), waitErr, outputErr, retry)
}
