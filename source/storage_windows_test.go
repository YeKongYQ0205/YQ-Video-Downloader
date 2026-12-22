package main

import (
	"bytes"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestPrivateTransferFilesRejectSharedData(t *testing.T) {
	p, b := parallelFixture(t)
	if err := p.prepareParts(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"movie.mp4.part", "movie.mp4.ytdl", filepath.Base(p.archive(0))} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			original := filepath.Join(dir, "saved")
			if err := os.WriteFile(original, []byte("my file"), 0600); err != nil {
				t.Fatal(err)
			}
			slot := filepath.Join(dir, "work")
			if err := os.Mkdir(slot, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(original, filepath.Join(slot, name)); err != nil {
				t.Skip("hard links unavailable", err)
			}
			if checkPartTree(slot, true) == nil {
				t.Error("shared file was accepted for writes by downloader")
			}
		})
	}
	original := filepath.Join(p.root, "saved")
	if err := os.MkdirAll(p.root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(original, []byte("my file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(original, p.archive(0)); err != nil {
		t.Skip("hard links unavailable", err)
	}
	if p.prepareOutput(b, 0) == nil {
		t.Error("shared archive accepted for a new transfer")
	}
}

func TestDouyinProtectsSharedPartialFile(t *testing.T) {
	src := append([]byte("\x00\x00\x00\x18ftypisom"), bytes.Repeat([]byte("A"), 52)...)
	for _, prefix := range [][]byte{[]byte("my file"), src[:32]} {
		dir := t.TempDir()
		original, path := filepath.Join(dir, "saved"), filepath.Join(dir, "video.part")
		if err := os.WriteFile(original, prefix, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(original, path); err != nil {
			t.Skip("hard links unavailable", err)
		}
		rt := dyTestHTTP(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Range") != "" {
				res := dyHTTPBody(206, src[32:])
				res.Header.Set("Content-Range", "bytes 32-63/64")
				return res, nil
			}
			return dyHTTPBody(200, src), nil
		})
		err := dyFetch(t.Context(), rt, dyPiece{size: 64, urls: []string{dyFile}}, path, func(int64) {})
		got, readErr := os.ReadFile(original)
		if err != dyStorage || readErr != nil || !bytes.Equal(got, prefix) {
			t.Errorf("did not protect other file, bytes before=%d after=%d err=%v", len(prefix), len(got), err)
		}
	}
}

func TestStoreRejectsRedirectedDirectories(t *testing.T) {
	p, _ := parallelFixture(t)
	outside := filepath.Join(p.bin, "unrelated")
	if err := os.MkdirAll(outside, 0755); err != nil {
		t.Fatal(err)
	}
	makeRedirect := func(name string) {
		t.Helper()
		if os.Symlink(outside, name) == nil {
			return
		}
		// Creating an NTFS junction works on ordinary Windows accounts
		// without developer mode or the symbolic-link privilege.
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command",
			"$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path $env:YQ_TEST_LINK -Target $env:YQ_TEST_TARGET | Out-Null")
		cmd.Env = append(os.Environ(), "YQ_TEST_LINK="+name, "YQ_TEST_TARGET="+outside)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("directory links unavailable: %v %s", err, output)
		}
	}
	makeRedirect(filepath.Join(p.bin, "DSH-Go"))
	if p.checkWork() == nil || p.saveRoot(p.root) == nil || p.cleanup() == nil {
		t.Fatal("accepted redirection into user data")
	}
	// Even beneath a validated batch, a junction must not redirect a single
	// deletion, resume, or complete cleanup into somebody else's directory.
	q, c := parallelFixture(t)
	if err := os.MkdirAll(q.work, 0700); err != nil {
		t.Fatal(err)
	}
	if err := q.save(c); err != nil {
		t.Fatal(err)
	}
	if err := q.prepareParts(); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(outside, "video.mp4")
	if err := os.WriteFile(sentinel, []byte("safe"), 0600); err != nil {
		t.Fatal(err)
	}
	redirect := filepath.Join(q.parts(), "01")
	makeRedirect(redirect)
	if !c.remove(q, 0) {
		t.Fatal("failed to mark slot removed")
	}
	if q.clearRemoved(c, 1) == nil {
		t.Fatal("accepted a redirected temporary slot")
	}
	if q.prepareParts() == nil || q.cleanup() == nil {
		t.Fatal("followed a directory redirect inside a batch")
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "safe" {
		t.Fatal("unrelated data affected")
	}
}

func TestCheckpointDoesNotFollowHardLink(t *testing.T) {
	p, b := parallelFixture(t)
	if err := os.MkdirAll(p.work, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(p.bin, "unrelated.mp4")
	if err := os.WriteFile(file, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(p.work, "task.json.tmp")); err != nil {
		t.Skip("hard links unavailable", err)
	}
	if err := p.save(b); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "saved" {
		t.Fatal("checkpoint damaged unrelated file")
	}
	if err := p.cleanup(); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "saved" {
		t.Fatal("cleanup damaged unrelated file")
	}
}
