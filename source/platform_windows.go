//go:build windows

package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only check the drive here. Opening or using the default creates the folder.
func defaultDownloadRoot(preferred, fallback string) string {
	if drive, err := os.Stat(filepath.Dir(preferred)); err == nil && drive.IsDir() {
		return preferred
	}
	return fallback
}

func dirs() (locations, error) {
	// Only resolve the configured path here. A missing or offline legacy
	// Downloads folder must not prevent starting with another destination.
	downloads, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return locations{}, err
	}
	local, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		return locations{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return locations{}, err
	}
	legacy := filepath.Join(downloads, "DSH-Go", "VideoBatch")
	return locations{
		root:       defaultDownloadRoot(`D:\YQ_Downloads`, legacy),
		legacyRoot: legacy,
		work:       filepath.Join(local, "DSH-Go", stateDirectory, "active"),
		bin:        filepath.Dir(exe),
	}, nil
}

func lock(p locations) (func(), error) {
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf(`Local\DSHVideoBatch_%x`, sha256.Sum256([]byte(strings.ToLower(p.work)))))
	m, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if m != 0 {
			windows.CloseHandle(m)
		}
		return nil, err
	}
	return func() { windows.CloseHandle(m) }, nil
}

// 资源管理器可能等待慢磁盘。仅合并同一目录的连点，命令循环仍能处理暂停、取消和播放查询。
// 后台只持有点击时的路径和窗口，不读之后的任务状态。
type folderResult struct {
	folder string
	err    error
}

type folderRequest struct {
	done    chan folderResult
	pending map[string]bool
}

func (f *folderRequest) start(p locations, path string, owner uintptr, open func(string, uintptr) error) {
	if f.pending[path] {
		return
	}
	if f.done == nil {
		f.done = make(chan folderResult, 1)
		f.pending = make(map[string]bool)
	}
	f.pending[path] = true
	done := f.done
	go func() {
		if path == p.root {
			if err := os.MkdirAll(path, 0755); err != nil {
				done <- folderResult{path, err}
				return
			}
		}
		done <- folderResult{path, open(path, owner)}
	}()
}

func openFolder(path string, owner uintptr) error {
	if !validPickerOwner(owner) {
		return windows.ERROR_INVALID_WINDOW_HANDLE
	}
	if !filepath.IsAbs(path) {
		return errors.New("invalid folder")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		return errors.New("folder not found")
	}
	dir, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("open")
	leave := enterPickerThread()
	defer leave()
	hr := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE)
	if hr != nil && hr != syscall.Errno(windows.S_FALSE) {
		return hr
	}
	defer windows.CoUninitialize()
	if !validPickerOwner(owner) {
		return windows.ERROR_INVALID_WINDOW_HANDLE
	}
	return windows.ShellExecute(windows.Handle(owner), verb, dir, nil, nil, windows.SW_SHOWNORMAL)
}

// FFREPORT enables a full command-line and debug log even at -v error.
// Keep report files out of the runtime directory, including for the media
// tools started indirectly by yt-dlp. Preserve the user's proxy settings.
func mediaToolEnvironment() []string {
	env := os.Environ()
	kept := env[:0]
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "FFREPORT") {
			kept = append(kept, entry)
		}
	}
	return kept
}

func downloader(p locations, args []string) *exec.Cmd {
	cmd := exec.Command(filepath.Join(p.bin, "yt-dlp.exe"), append([]string{"--ffmpeg-location", p.bin}, args...)...)
	cmd.Env = mediaToolEnvironment()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd
}

// A private Windows job keeps yt-dlp and its merge processes together. Closing
// this handle on pause or application shutdown stops only this download's subtree.
func startProcess(cmd *exec.Cmd) (func(), error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	release := func() { windows.CloseHandle(job) }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		release()
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		release()
		return nil, err
	}
	child, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, child)
		windows.CloseHandle(child)
	}
	if err != nil {
		release()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	return release, nil
}
