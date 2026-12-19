package module

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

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
