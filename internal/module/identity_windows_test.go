package module

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
)

func TestWindowsDirectoryIdentity(t *testing.T) {
	root := t.TempDir()
	path := mkdir(t, root, "cache")
	before := identity(path)
	if before == "" || identity(path) != before {
		t.Fatal("missing or unstable directory identity")
	}
	if err := os.Rename(path, filepath.Join(root, "old")); err != nil {
		t.Fatal(err)
	}
	mkdir(t, root, "cache")
	if after := identity(path); after == "" || after == before {
		t.Fatal("replacement not detected")
	}
}

func TestWindowsUnknownIdentityBlocksAction(t *testing.T) {
	it := item.Item{Level: item.Review, Action: item.Action{Kind: item.Folder}}
	if verifiedIdentity(&it, filepath.Join(t.TempDir(), "missing")) != "" || it.Selectable() || !it.Has("unknown_identity") {
		t.Fatalf("unexpected identity result: %+v", it)
	}
}
