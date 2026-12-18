package main

import (
	"errors"
	"testing"
	"time"
)

func TestOpenFolderIsAsynchronousAndCoalesced(t *testing.T) {
	gate := make(chan struct{})
	defer close(gate)
	started := make(chan string, 2)
	complete := make(chan struct{}, 1)
	p, _ := parallelFixture(t)
	path := p.root
	var opening folderRequest
	go func() {
		open := func(folder string, owner uintptr) error {
			if owner != 99 {
				t.Error("wrong owner")
			}
			started <- folder
			<-gate
			return nil
		}
		opening.start(p, path, 99, open)
		opening.start(p, path, 99, open)
		complete <- struct{}{}
	}()
	select {
	case <-complete:
	case <-time.After(2 * time.Second):
		t.Fatal("folder blocked control commands")
	}
	if folder := <-started; folder != path {
		t.Fatal("opened wrong directory")
	}
	gate <- struct{}{}
	select {
	case result := <-opening.done:
		if result.folder != path || result.err != nil {
			t.Fatal("lost target path")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("lost completion")
	}
	select {
	case <-started:
		t.Fatal("duplicate shell request")
	default:
	}
	delete(opening.pending, path)
	opening.start(p, "changed", 99, func(string, uintptr) error { return errors.New("not found") })
	if result := <-opening.done; result.err == nil || result.folder != "changed" {
		t.Fatal("subsequent error lost")
	}
}

func TestOpeningAnotherBatchWhileFirstFolderIsSlow(t *testing.T) {
	p, b := parallelFixture(t)
	a, c := p.out(b), p.out(newTask(b.URLs))
	var opening folderRequest
	gate := make(chan struct{})
	defer close(gate)
	open := func(path string, _ uintptr) error {
		if path == a {
			<-gate
		}
		return nil
	}
	opening.start(p, a, 99, open)
	opening.start(p, c, 99, open)
	select {
	case result := <-opening.done:
		if result.folder != c || result.err != nil {
			t.Fatal("wrong folder", result)
		}
	case <-time.After(time.Second):
		t.Fatal("other batch's folder request lost")
	}
}
