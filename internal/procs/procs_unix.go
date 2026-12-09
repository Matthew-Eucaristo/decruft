//go:build darwin || freebsd || openbsd || netbsd

package procs

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func snapshotOS() *Table {
	t := &Table{}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	byPID := map[int]int{}
	if out, err := exec.CommandContext(ctx, tool("ps", "/bin/ps"), "-axo", "pid=,comm=").Output(); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			f := strings.Fields(sc.Text())
			if len(f) < 2 {
				continue
			}
			pid, err := strconv.Atoi(f[0])
			if err != nil {
				continue
			}
			byPID[pid] = len(t.Procs)
			t.Procs = append(t.Procs, Proc{PID: pid, Command: filepath.Base(strings.Join(f[1:], " "))})
		}
	}
	if out, err := exec.CommandContext(ctx, tool("ps", "/bin/ps"), "-axo", "pid=,args=").Output(); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(out))
		buf := make([]byte, 0, 64*1024)
		sc.Buffer(buf, 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			sp := strings.IndexAny(line, " \t")
			if sp <= 0 {
				continue
			}
			pid, err := strconv.Atoi(line[:sp])
			if err != nil {
				continue
			}
			args := strings.TrimSpace(line[sp+1:])
			if i, ok := byPID[pid]; ok {
				t.Procs[i].Args = args
			}
		}
	}
	out, _ := exec.CommandContext(ctx, tool("lsof", "/usr/sbin/lsof"), "-n", "-P", "-w", "-d", "cwd", "-F", "pn").Output()
	if len(out) == 0 {
		return t
	}
	t.CwdKnown = true
	pid := -1
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			if i, ok := byPID[pid]; ok {
				t.Procs[i].Cwd = line[1:]
			} else if pid > 0 {
				byPID[pid] = len(t.Procs)
				t.Procs = append(t.Procs, Proc{PID: pid, Cwd: line[1:]})
			}
		}
	}
	return t
}

func tool(name, fallback string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return fallback
}
