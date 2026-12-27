package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestFileSystemLimitAndUTF16Names(t *testing.T) {
	for _, fs := range []string{"NTFS", "exFAT", "FAT32", "fat"} {
		b, w := fileLimit(fs, []sizeEstimate{{Bytes: 4 << 30}})
		limited := fs == "FAT32" || fs == "fat"
		if (b != "") != limited || w != "" {
			t.Error(fs, b, w)
		}
		b, w = fileLimit(fs, []sizeEstimate{{Bytes: 4 << 30, Estimated: true}})
		if b != "" || (w != "") != limited {
			t.Error(fs, b, w)
		}
		if block, _ := fileLimit(fs, []sizeEstimate{{Bytes: 4<<30 - 1}}); block != "" {
			t.Error("off by one", fs)
		}
	}
	if !validOutputName("中文 & 空格 [1].mp4") || !validOutputName(strings.Repeat("视", 251)+".mp4") {
		t.Fatal("rejected legal filename")
	}
	for _, bad := range []string{strings.Repeat("视", 252) + ".mp4", strings.Repeat("📷", 126) + ".mp4", "bad?.mkv", "..\\outside.mp4", "C:stream.mp4", "NUL.mp4"} {
		if validOutputName(bad) {
			t.Error("accepted invalid or too long name")
		}
	}
}

func TestBoundedShareProbeAndLateResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		var probes probeSet[int]
		gate := make(chan struct{})
		probe := func() (int, error) { calls.Add(1); <-gate; return 1, nil }
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		done := make(chan error, 12)
		for i := 0; i < 12; i++ {
			go func() { _, e := probes.get(ctx, "share", probe); done <- e }()
		}
		for i := 0; i < 12; i++ {
			if e := <-done; !errors.Is(e, context.DeadlineExceeded) {
				t.Fatal(e)
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("started %d underlying requests", calls.Load())
		}
		for i := 0; i < 3; i++ {
			c, end := context.WithTimeout(t.Context(), time.Second)
			_, _ = probes.get(c, string(rune('a'+i)), probe)
			end()
		}
		if _, e := probes.get(t.Context(), "overflow", probe); !errors.Is(e, errProbeBusy) {
			t.Fatal("unbounded probes", e)
		}
		close(gate)
		synctest.Wait()
		got, e := probes.get(t.Context(), "share", func() (int, error) { return 2, nil })
		if got != 2 || e != nil {
			t.Fatal("late result reused", got, e)
		}
	})
}

func TestDeferredBatchOnlyCreatesOnConfirmedParent(t *testing.T) {
	for _, replace := range []bool{true, false} {
		p, seed := parallelFixture(t)
		b := newTask(seed.URLs[:1])
		b.Selection, b.Expanded = []int{0}, true
		b.Root = filepath.Join(filepath.Dir(p.root), "模拟共享")
		if os.Mkdir(b.Root, 0755) != nil {
			t.Fatal("root")
		}
		proof, err := folderIdentity(b.Root)
		if err != nil {
			t.Fatal(err)
		}
		b.ParentIdentity = proof
		d, err := p.createBoundBatch(&b)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(d.out(b)); !os.IsNotExist(err) {
			t.Fatal("command loop created remote folder")
		}
		if replace {
			if os.Rename(b.Root, b.Root+"-before") != nil || os.Mkdir(b.Root, 0755) != nil {
				t.Fatal("remap")
			}
		}
		b, err = d.load()
		if err != nil {
			t.Fatal(err)
		}
		err = d.openDestination(&b)
		if replace {
			if !errors.Is(err, errDestinationChanged) {
				t.Errorf("accepted changed parent %v", err)
			}
			if _, e := os.Stat(d.out(b)); !os.IsNotExist(e) {
				t.Error("unexpected write")
			}
		} else if err != nil || b.ParentIdentity != "" || b.Destination == "" {
			t.Fatal("did not bind", err)
		}
	}
}

func TestMappedShareCanonicalization(t *testing.T) {
	for _, tc := range []struct{ path, remote, want string }{
		{`Z:\节目\选择`, `\\Nas\Media`, `\\nas\media\节目\选择`},
		{`z:\下载`, `\\NAS\Media\Video`, `\\nas\media\video\下载`},
		{`X:\`, `\\nas\volume`, `\\nas\volume`},
		{`X:\原目录\..\其他`, `\\nas\media`, ""},
		{`Z:\作品`, `C:\local`, ""},
		{`Z:\作品`, `\\nas`, ""},
		{`Z:\作品`, `\\.\UNC\nas\share`, ""},
		{`Z:relative`, `\\nas\media`, ""},
	} {
		got, err := mappedShareName(tc.path, tc.remote)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("mapped alias %q=%q %v", tc.path, got, err)
		}
	}
}
