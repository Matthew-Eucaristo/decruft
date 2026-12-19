package module

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
)

func TestMeasureBuildExcludesAPFSClone(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "build")
	if err := os.Mkdir(build, 0700); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "source")
	if err := os.WriteFile(src, make([]byte, 1<<20), 0600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("/bin/cp", "-c", src, filepath.Join(build, "output")).Run(); err != nil {
		t.Fatal(err)
	}
	got := measure(build)
	if got.Bytes < 1<<20 || got.Frees < 0 || got.Frees >= got.Bytes {
		t.Fatalf("expected shared blocks in build: %+v", got)
	}
}

func TestOpenFileBlocksIdleCache(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "held open"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("x"); err != nil {
		t.Fatal(err)
	}
	env := System()
	env.RefreshProcs()
	it, ok := build(env, spec{kind: "desktop-app-cache", path: dir})
	if !ok || it.Level != item.Live || !it.Has("open_files") || it.Selectable() {
		t.Fatalf("%+v", it)
	}
}

func TestHeavyOutputQueueCancels(t *testing.T) {
	root := t.TempDir()
	brew := filepath.Join(root, "brew")
	if err := os.WriteFile(brew, []byte("#!/bin/sh\ntouch \"$1/ready\"\nwhile [ ! -f \"$1/done\" ]; do sleep 0.02; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run := systemOutput()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := run(ctx, nil, brew, root); done <- err }()
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("unexpected exit: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	queued, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	if _, err := run(queued, nil, filepath.Join(root, "pip3")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued probe: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "done"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
