package procs

import (
	"path/filepath"
	"testing"
)

func TestTableQueries(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "app")
	other := dir + "-other"

	tbl := &Table{
		SelfPID:  1,
		CwdKnown: true,
		Procs: []Proc{
			{PID: 1, Command: "go", Args: "go test ./...", Cwd: dir},
			{PID: 10, Command: "compile.exe", Args: "/usr/local/go/pkg/tool/compile " + filepath.Join(sub, "main.go"), Cwd: "/tmp"},
			{PID: 20, Command: "node", Args: "node next dev", Cwd: sub},
			{PID: 30, Command: "python3", Args: "python3 -m pytest " + other, Cwd: other},
		},
	}

	if !tbl.Running("compile") || !tbl.Running("COMPILE.EXE") {
		t.Fatal("expected compile to match case-insensitively without .exe")
	}
	if tbl.Running("go") {
		t.Fatal("self PID should be excluded")
	}
	if len(tbl.MatchingArgs([]string{"node"}, "next")) != 1 {
		t.Fatal("expected node next dev match")
	}
	inside := tbl.Inside(dir)
	if len(inside) != 2 {
		t.Fatalf("expected 2 procs inside %s (cwd + arg), got %+v", dir, inside)
	}
	if got := FormatList(inside, 1); got != "compile.exe (10) and 1 more" {
		t.Fatalf("unexpected FormatList: %q", got)
	}
}

func TestSnapshotDoesNotPanic(t *testing.T) {
	tbl := Snapshot()
	if tbl == nil {
		t.Fatal("nil snapshot")
	}
}
