//go:build !darwin && !freebsd && !openbsd && !netbsd && !linux && !windows

package procs

func snapshotOS() *Table {
	return &Table{}
}
