package procs

import (
	"os"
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

func TestSharedWorkingDirectoriesAndParent(t *testing.T) {
	root := t.TempDir()
	table := &Table{Procs: []Proc{
		{PID: os.Getppid(), Command: "go", Args: "go run .", Cwd: root},
		{PID: os.Getpid(), Command: "decruft", Cwd: root},
		{PID: os.Getpid() + 10000, Command: "go", Args: "go run .", Cwd: root},
		{PID: os.Getpid() + 10001, Command: "node", Cwd: root},
		{PID: os.Getpid() + 10002, Command: "node", Cwd: root + "-other"},
	}}
	for range 2 {
		if got := table.Inside(root); len(got) != 2 || got[0].Command != "go" || got[1].Command != "node" {
			t.Fatalf("wrong processes: %+v", got)
		}
		if got := table.MatchingArgs([]string{"go"}, " run "); len(got) != 1 || got[0].PID != os.Getpid()+10000 {
			t.Fatalf("go process: %+v", got)
		}
	}
}
