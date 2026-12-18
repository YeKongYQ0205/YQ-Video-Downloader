//go:build windows

// Desktop builds do not expose the browser installation or registration modes.
package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const stateDirectory = "VideoBatchDesktop"

func desktopOwner(args []string) (uintptr, bool) {
	if len(args) != 2 || args[0] != "--desktop" {
		return 0, false
	}
	raw, ok := strings.CutPrefix(args[1], "--parent-window=")
	n, err := strconv.ParseUint(raw, 10, strconv.IntSize)
	return uintptr(n), ok && err == nil && n != 0
}

func main() {
	owner, ok := desktopOwner(os.Args[1:])
	if !ok {
		return
	}
	for _, stream := range []*os.File{os.Stdin, os.Stdout} {
		if info, err := stream.Stat(); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return
		}
	}
	blocked := func(msg string) { _ = writeMessage(os.Stdout, view{Status: "blocked", Message: msg}) }
	p, err := dirs()
	if err != nil {
		blocked("找不到 Windows 下载目录或应用数据目录。请检查当前用户的文件夹设置。")
		return
	}
	if p.checkStateRoot() != nil {
		blocked("无法安全访问桌面版的未完成任务。请检查本地应用数据目录。")
		return
	}
	for _, name := range []string{"yt-dlp.exe", "ffmpeg.exe", "ffprobe.exe"} {
		info, err := os.Stat(filepath.Join(p.bin, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			blocked("下载工具不可用，请完整解压桌面版后重试。缺少 " + name)
			return
		}
	}
	unlock, err := lock(p)
	if err != nil {
		blocked("另一个桌面窗口正在使用下载引擎。请切回该窗口，或稍后重试。")
		return
	}
	defer unlock()
	session(p, owner, pickFolder)
}
