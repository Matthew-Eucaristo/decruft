//go:build darwin

package size

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestDarwinBulkMatchesGenericIncludingClonesAndHardlinks(t *testing.T) {
	root := t.TempDir()
	tree := filepath.Join(root, "tree")
	store := filepath.Join(root, "store")
	_ = os.MkdirAll(filepath.Join(tree, "sub", ".git"), 0o755)
	_ = os.MkdirAll(filepath.Join(tree, ".cache"), 0o755)
	_ = os.MkdirAll(store, 0o755)

	data := make([]byte, 128*1024)
	for i := range data {
		data[i] = byte(i)
	}
	_ = os.WriteFile(filepath.Join(tree, "sub", "a.bin"), data, 0o644)
	_ = os.WriteFile(filepath.Join(tree, "sub", "dup.bin"), data, 0o644)
	_ = os.Link(filepath.Join(tree, "sub", "dup.bin"), filepath.Join(tree, "sub", "dup2.bin"))
	_ = os.WriteFile(filepath.Join(store, "shared.bin"), data, 0o644)
	_ = os.Link(filepath.Join(store, "shared.bin"), filepath.Join(tree, "sub", "from-store.bin"))
	// APFS copy-on-write clone
	_ = exec.Command("/bin/cp", "-c", filepath.Join(store, "shared.bin"), filepath.Join(tree, "sub", "cloned.bin")).Run()
	_ = os.Symlink(store, filepath.Join(tree, "link"))

	old := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	for _, f := range []string{"a.bin", "dup.bin", "from-store.bin", "cloned.bin"} {
		_ = os.Chtimes(filepath.Join(tree, "sub", f), old, old)
	}
	_ = os.WriteFile(filepath.Join(tree, ".cache", "fresh"), []byte("x"), 0o644)

	opts := Options{
		SkipNewest:  func(rel string, _ bool) bool { return rel == ".cache" },
		CheckClones: true,
	}
	fast := Measure(tree, opts)

	// Measure with dirGeneric directly to verify equivalence.
	w := &walker{root: tree, opts: opts, sem: make(chan struct{}, 4), links: map[fileID]*link{}}
	fi, err := os.Lstat(tree)
	if err != nil {
		t.Fatal(err)
	}
	n, id, _ := diskUsage(fi)
	w.dev = id.dev
	w.alloc.Add(n)
	w.dirGeneric(tree, "", false)
	w.wg.Wait()
	for _, l := range w.links {
		if l.seen < l.nlink {
			w.shared.Add(l.bytes)
		}
	}
	gen := Result{
		Size:   Size{Allocated: w.alloc.Load(), Shared: w.shared.Load(), Files: w.files.Load()},
		Newest: time.Unix(0, w.newest.Load()),
		Repo:   w.repo.Load(),
	}

	if fast.Size.Files != gen.Size.Files {
		t.Fatalf("files mismatch: bulk=%d generic=%d", fast.Size.Files, gen.Size.Files)
	}
	if fast.Size.Allocated != gen.Size.Allocated {
		t.Fatalf("allocated mismatch: bulk=%d generic=%d", fast.Size.Allocated, gen.Size.Allocated)
	}
	if fast.Size.Shared != gen.Size.Shared {
		t.Fatalf("shared mismatch: bulk=%d generic=%d", fast.Size.Shared, gen.Size.Shared)
	}
	if fast.Repo != gen.Repo || !fast.Repo {
		t.Fatalf("repo mismatch: bulk=%v generic=%v", fast.Repo, gen.Repo)
	}
	if !fast.Newest.Equal(gen.Newest) {
		t.Fatalf("newest mismatch: bulk=%v generic=%v", fast.Newest, gen.Newest)
	}
}

func TestBulkMultipleBatches(t *testing.T) {
	root := t.TempDir()
	for i := range 350 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("%04d.bin", i)), []byte("data"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := Measure(root, Options{CheckClones: true})
	if got.Size.Files != 350 || got.Unreadable != 0 {
		t.Fatalf("%+v", got)
	}
}
