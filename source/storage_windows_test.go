package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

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
	q.clearInput(c, 0)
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
