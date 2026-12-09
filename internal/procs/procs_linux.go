//go:build linux

package procs

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func snapshotOS() *Table {
	return fromProc("/proc")
}

func fromProc(root string) *Table {
	t := &Table{CwdKnown: true}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.CwdKnown = false
		return t
	}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		dir := filepath.Join(root, e.Name())
		comm, _ := os.ReadFile(filepath.Join(dir, "comm"))
		cmdline, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
		cwd, _ := os.Readlink(filepath.Join(dir, "cwd"))
		args := strings.TrimSpace(string(bytes.ReplaceAll(cmdline, []byte{0}, []byte{' '})))
		t.Procs = append(t.Procs, Proc{
			PID:     pid,
			Command: strings.TrimSpace(string(comm)),
			Args:    args,
			Cwd:     cwd,
		})
	}
	return t
}
