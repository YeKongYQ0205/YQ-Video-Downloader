//go:build windows

package main

import (
	"archive/zip"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
)

//go:embed yq_budget.py
var budgetPlugin []byte

// Only our embedded module is visible to the downloader. No user plugins,
// extra Python installation, network proxy, media URLs or rate control files.
func writeBudgetPlugin(dir string) error {
	f, err := os.OpenFile(filepath.Join(dir, "meter.zip"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	dst, err := z.Create("yt_dlp_plugins/postprocessor/yq_budget.py")
	if err == nil {
		_, err = dst.Write(budgetPlugin)
	}
	return errors.Join(err, z.Close(), f.Close())
}

// A fresh duplex pipe for one command. It accepts exactly one local client
// and exchanges byte counts and acknowledgements only. Start listening
// before launching the process, so even early startup failures can cancel.
func meterDownloader(parent context.Context, cmd *exec.Cmd, b *mediaBudget) (func(), error) {
	dir, err := os.MkdirTemp("", "YQ-Media-")
	if err != nil {
		return nil, err
	}
	cleanup := func() { _ = os.Remove(filepath.Join(dir, "meter.zip")); _ = os.Remove(dir) }
	if err = writeBudgetPlugin(dir); err != nil {
		cleanup()
		return nil, err
	}

	var id [16]byte
	rand.Read(id[:])
	name := "\\\\.\\pipe\\YQ-Media-" + hex.EncodeToString(id[:])
	path, _ := windows.UTF16PtrFromString(name)
	h, err := windows.CreateNamedPipe(path, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_FIRST_PIPE_INSTANCE|windows.FILE_FLAG_OVERLAPPED, windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 4096, 4096, 0, nil)
	if err != nil {
		cleanup()
		return nil, err
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(h)
		cleanup()
		return nil, err
	}
	op := &windows.Overlapped{HEvent: event}
	err = windows.ConnectNamedPipe(h, op)
	if err != nil && err != windows.ERROR_IO_PENDING && err != windows.ERROR_PIPE_CONNECTED {
		windows.CloseHandle(event)
		windows.CloseHandle(h)
		cleanup()
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func(pending bool) {
		defer close(done)
		defer windows.CloseHandle(event)
		if pending {
			stopped := make(chan struct{})
			detach := context.AfterFunc(ctx, func() { windows.CancelIoEx(h, op); close(stopped) })
			var n uint32
			err := windows.GetOverlappedResult(h, op, &n, true)
			if !detach() {
				<-stopped
			}
			if err != nil {
				windows.CloseHandle(h)
				return
			}
		}
		f := os.NewFile(uintptr(h), name)
		defer f.Close()
		detach := context.AfterFunc(ctx, func() { _ = f.Close() })
		defer detach()
		var msg [8]byte
		for {
			if _, err := io.ReadFull(f, msg[:]); err != nil {
				return
			}
			n := binary.LittleEndian.Uint64(msg[:])
			if n == 0 || n > 1<<34 || b.wait(ctx, int(n)) != nil {
				return
			}
			if _, err := f.Write([]byte{'+'}); err != nil {
				return
			}
		}
	}(err == windows.ERROR_IO_PENDING)
	// A bounded block limits overshoot on low rates and avoids charging a
	// resumed stream for old bytes. Fragment requests share the same budget.
	block := strconv.Itoa(max(1024, min(64<<10, b.chunk())))
	cmd.Args = append(cmd.Args, "--plugin-dirs", dir, "--use-postprocessor", "YQBudget:when=before_dl", "--buffer-size", block, "--no-resize-buffer")
	env := cmd.Environ()
	cmd.Env = env[:0]
	for _, v := range env {
		k, _, _ := strings.Cut(v, "=")
		if !strings.EqualFold(k, "YTDLP_NO_PLUGINS") && !strings.EqualFold(k, "YQ_MEDIA_PIPE") && !strings.EqualFold(k, "YQ_MEDIA_BLOCK") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "YQ_MEDIA_PIPE="+name, "YQ_MEDIA_BLOCK="+block)
	return sync.OnceFunc(func() { cancel(); <-done; cleanup() }), nil
}
