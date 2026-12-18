package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBiliReuseOnlyCurrentCompletedTrack(t *testing.T) {
	for _, mode := range []string{"complete", "unknown-size", "old", "partial", "wrong-track", "not-finished",
		"truncated", "wrong-size", "changed", "other-round", "existing"} {
		t.Run(mode, func(t *testing.T) {
			p, b := parallelFixture(t)
			from := filepath.Join(p.parts(), "01", "b-first")
			next := filepath.Join(p.parts(), "01", "b-next")
			for _, dir := range []string{from, next} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path, data string) {
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const suffix = ".fb80-7.mp4"
			v := biliRouteVideo{suffix: suffix, size: 5}
			file := "临时成品" + suffix
			state := view{Status: "merging", Bytes: 5, Size: 5}
			switch mode {
			case "unknown-size":
				v.size = 0
			case "old":
				write(filepath.Join(from, file), "older")
			case "partial":
				file += ".part"
			case "wrong-track":
				file = "临时成品.fb112-7.mp4"
			case "not-finished":
				state.Status = "downloading"
			case "truncated":
				state.Size = 6
			case "wrong-size":
				v.size = 6
			case "existing":
				write(filepath.Join(next, file), "keep")
			}
			count := 0
			report := v.observe(p, b, from, func(view) { count++ })
			src, dst := filepath.Join(from, file), filepath.Join(next, file)
			if mode != "old" {
				write(src, "video")
			}
			report(state)
			if count != 1 {
				t.Fatal("progress lost")
			}
			if mode == "changed" {
				write(src, "changed")
			}
			if mode == "other-round" {
				v = biliRouteVideo{suffix: suffix, size: 5}
			}
			v.observe(p, b, next, func(view) {})
			switch mode {
			case "complete", "unknown-size":
				a, e1 := os.Stat(src)
				z, e2 := os.Stat(dst)
				if e1 != nil || e2 != nil || !os.SameFile(a, z) {
					t.Fatal("expected a hard link to this round's completed track", e1, e2)
				}
			case "existing":
				if got, err := os.ReadFile(dst); err != nil || string(got) != "keep" {
					t.Fatal("existing file changed")
				}
			default:
				if _, err := os.Lstat(dst); !os.IsNotExist(err) {
					t.Fatal("unexpected track reuse", err)
				}
			}
		})
	}
}
