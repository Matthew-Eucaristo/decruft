package module

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
