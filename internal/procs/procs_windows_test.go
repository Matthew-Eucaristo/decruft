package procs

import "testing"

func TestMissingProcessToolsBlockCleanup(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if !snapshotOS().OpenIncomplete {
		t.Fatal("unverified process list was trusted")
	}
}
