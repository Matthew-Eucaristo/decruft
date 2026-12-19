//go:build darwin || freebsd || openbsd || netbsd

package procs

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func snapshotOS() *Table {
	t := &Table{OpenIncomplete: true}
	psOK := false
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
		psOK = sc.Err() == nil && len(byPID) > 0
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
		psOK = psOK && sc.Err() == nil && len(out) > 0
	} else {
		psOK = false
	}
	cmd := exec.CommandContext(ctx, tool("lsof", "/usr/sbin/lsof"), "-n", "-P", "-w", "-F", "pfn")
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return t
	}
	sc := bufio.NewScanner(out)
	t.readOpen(sc, byPID)
	if sc.Err() != nil {
		out.Close()
	}
	err = cmd.Wait()
	t.OpenIncomplete = !psOK || err != nil || sc.Err() != nil || !t.CwdKnown
	return t
}

func (t *Table) readOpen(sc *bufio.Scanner, byPID map[int]int) {
	pid := -1
	cwd := false
	paths := map[string]struct{}{}
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(string(line[1:]))
			cwd = false
		case 'f':
			cwd = string(line) == "fcwd"
		case 'n':
			if pid <= 0 || line[1] != '/' {
				continue
			}
			if cwd {
				t.CwdKnown = true
				if i, ok := byPID[pid]; ok {
					t.Procs[i].Cwd = string(line[1:])
				} else {
					byPID[pid] = len(t.Procs)
					t.Procs = append(t.Procs, Proc{PID: pid, Cwd: string(line[1:])})
				}
			}
			if _, exists := paths[string(line[1:])]; !exists {
				paths[string(line[1:])] = struct{}{}
			}
		}
	}
	t.openPaths = make([]string, 0, len(paths))
	for path := range paths {
		t.openPaths = append(t.openPaths, strings.ToLower(path))
	}
	sort.Strings(t.openPaths)
}

func tool(name, fallback string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return fallback
}
