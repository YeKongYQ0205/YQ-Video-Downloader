//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPrivateMediaToolReports(t *testing.T) {
	p := locations{bin: os.Getenv("VB_BIN")}
	if p.bin == "" {
		t.Skip("set VB_BIN for bundled media tool checks")
	}
	t.Setenv("FFREPORT", "file=sample-%p.log")
	t.Setenv("NO_PROXY", "localhost")
	dir := t.TempDir()
	for _, name := range []string{"ffmpeg", "ffprobe"} {
		cmd := dyTool(t.Context(), p, name, "-version")
		cmd.Dir = dir
		if err := cmd.Run(); err != nil {
			t.Fatal(name, err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) > 0 {
		t.Errorf("media tools created %d unintended reports", len(files))
	}
	// The downloader can start its own media tools. It should still receive
	// the normal networking environment, without the diagnostic report flag.
	network := false
	for _, entry := range downloader(p, nil).Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if strings.EqualFold(key, "FFREPORT") {
			t.Error("nested media tool would inherit the report setting")
		}
		network = network || strings.EqualFold(key, "NO_PROXY") && value == "localhost"
	}
	if !network || os.Getenv("FFREPORT") != "file=sample-%p.log" {
		t.Fatal("unrelated environment or parent setting changed")
	}
}

func TestDesktopEntry(t *testing.T) {
	if h, ok := desktopOwner([]string{"--desktop", "--parent-window=440033"}); !ok || h != 440033 {
		t.Fatal("missing window owner")
	}
	for _, args := range [][]string{nil, {"--install"}, {"--uninstall"}, {"https://invalid.example/", "--parent-window=1"},
		{"--desktop", "--parent-window=0"}, {"--desktop", "--parent-window=-1"}, {"--desktop", "1"},
		{"--desktop", "--parent-window=1", "--install"}} {
		if _, ok := desktopOwner(args); ok {
			t.Fatalf("unexpected entry point accepted: %q", args)
		}
	}
}

func TestDesktopStateIsolation(t *testing.T) {
	p, err := dirs()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(filepath.Dir(p.work)) != "VideoBatchDesktop" || filepath.Base(p.legacyRoot) != "VideoBatch" {
		t.Fatal("desktop state or default output changed")
	}
	want := p.legacyRoot
	if drive, err := os.Stat(`D:\`); err == nil && drive.IsDir() {
		want = `D:\YQ_Downloads`
	}
	if p.root != want {
		t.Fatalf("unexpected default download directory: %q", p.root)
	}
	p.work = filepath.Join(t.TempDir(), "DSH-Go", "VideoBatch", "active")
	if p.checkWork() == nil {
		t.Fatal("browser state must never be a desktop cleanup target")
	}
}

func TestDefaultDownloadDirectory(t *testing.T) {
	base := t.TempDir()
	preferred := filepath.Join(base, "drive", "YQ_Downloads")
	fallback := filepath.Join(base, "Downloads", "DSH-Go", "VideoBatch")
	if got := defaultDownloadRoot(preferred, fallback); got != fallback {
		t.Fatalf("unavailable drive did not fall back to Downloads: %q", got)
	}
	if err := os.Mkdir(filepath.Dir(preferred), 0755); err != nil {
		t.Fatal(err)
	}
	if got := defaultDownloadRoot(preferred, fallback); got != preferred {
		t.Fatalf("new folder on an available drive was not selected: %q", got)
	}
}

func TestStartupWithMissingDownloads(t *testing.T) {
	// The shell can cache known folders on the first call in a process.
	if os.Getenv("YQ_TEST_MISSING_DOWNLOADS") != "1" {
		profile := t.TempDir()
		local := filepath.Join(profile, "AppData", "Local")
		if err := os.MkdirAll(local, 0700); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestStartupWithMissingDownloads$", "-test.v")
		cmd.Env = append(os.Environ(), "USERPROFILE="+profile, "LOCALAPPDATA="+local, "YQ_TEST_MISSING_DOWNLOADS=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if strings.Contains(string(out), "--- SKIP:") {
			t.Skip("Downloads is redirected outside the isolated profile")
		}
		return
	}
	configured, err := windows.KnownFolderPath(windows.FOLDERID_Downloads, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(filepath.Dir(configured), os.Getenv("USERPROFILE")) {
		t.Skip("Downloads is redirected outside the isolated profile")
	}
	p, err := dirs()
	if err != nil || p.legacyRoot != filepath.Join(configured, "DSH-Go", "VideoBatch") {
		t.Fatal("could not start with an absent Downloads folder", err)
	}
	if _, err := os.Stat(configured); !os.IsNotExist(err) {
		t.Fatal("starting the engine created the Downloads folder")
	}
}
