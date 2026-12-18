//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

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
