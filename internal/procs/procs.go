package procs

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/Matthew-Eucaristo/decruft/internal/pathx"
)

type Proc struct {
	PID     int
	Command string
	Args    string
	Cwd     string

	realCwd string
	lowArgs string
	normCmd string
	ignored bool
}

type Table struct {
	Procs          []Proc
	CwdKnown       bool
	OpenIncomplete bool
	openPaths      []string
	SelfPID        int
	once           sync.Once
}

func (t *Table) OpenUnder(path string) bool {
	if t == nil || path == "" || len(t.openPaths) == 0 {
		return false
	}
	path = strings.ToLower(pathx.Real(path))
	i := sort.SearchStrings(t.openPaths, path)
	if i < len(t.openPaths) && t.openPaths[i] == path {
		return true
	}
	prefix := path + string(filepath.Separator)
	i = sort.SearchStrings(t.openPaths, prefix)
	return i < len(t.openPaths) && strings.HasPrefix(t.openPaths[i], prefix)
}

func Snapshot() *Table {
	t := snapshotOS()
	if t.SelfPID == 0 {
		t.SelfPID = os.Getpid()
	}
	t.Prepare()
	return t
}

func (t *Table) Prepare() {
	if t == nil {
		return
	}
	t.once.Do(func() {
		fold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
		self := t.selfPID()
		cwds := make(map[string]string)
		for i := range t.Procs {
			p := &t.Procs[i]
			p.normCmd = normCmd(p.Command)
			p.ignored = p.PID == self || (p.normCmd == "go" && strings.Contains(p.Args, " run ") && self == os.Getpid() && p.PID == os.Getppid())
			if p.Cwd != "" {
				real, ok := cwds[p.Cwd]
				if !ok {
					real = pathx.Real(p.Cwd)
					if fold {
						real = strings.ToLower(real)
					}
					cwds[p.Cwd] = real
				}
				p.realCwd = real
			}
			if p.Args != "" {
				if fold {
					p.lowArgs = strings.ToLower(p.Args)
				} else {
					p.lowArgs = p.Args
				}
			}
		}
	})
}

func normCmd(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	base := filepath.Base(strings.ReplaceAll(name, `\`, `/`))
	base = strings.ToLower(base)
	return strings.TrimSuffix(base, ".exe")
}

func (t *Table) selfPID() int {
	if t != nil && t.SelfPID > 0 {
		return t.SelfPID
	}
	return os.Getpid()
}

func (t *Table) Running(names ...string) bool {
	return len(t.Matching(names...)) > 0
}

func (t *Table) Matching(names ...string) []Proc {
	if t == nil || len(names) == 0 {
		return nil
	}
	t.Prepare()
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[normCmd(n)] = true
	}
	var out []Proc
	for _, p := range t.Procs {
		if p.ignored {
			continue
		}
		if want[p.normCmd] {
			out = append(out, p)
		}
	}
	return out
}

func (t *Table) MatchingArgs(cmdNames []string, argNeedles ...string) []Proc {
	if t == nil || len(argNeedles) == 0 {
		return nil
	}
	t.Prepare()
	var want map[string]bool
	if len(cmdNames) > 0 {
		want = make(map[string]bool, len(cmdNames))
		for _, n := range cmdNames {
			want[normCmd(n)] = true
		}
	}
	lowNeedles := make([]string, len(argNeedles))
	for i, n := range argNeedles {
		lowNeedles[i] = strings.ToLower(n)
	}
	var out []Proc
	for _, p := range t.Procs {
		if p.ignored || p.Args == "" {
			continue
		}
		if want != nil && !want[p.normCmd] {
			continue
		}
		hay := p.lowArgs
		if runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
			hay = strings.ToLower(p.Args)
		}
		for _, needle := range lowNeedles {
			if strings.Contains(hay, needle) {
				out = append(out, p)
				break
			}
		}
	}
	return out
}

func (t *Table) Inside(dir string) []Proc {
	if t == nil || dir == "" {
		return nil
	}
	t.Prepare()
	cleanDir := filepath.Clean(dir)
	realDir := pathx.Real(dir)
	fold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	argClean, argReal := cleanDir, realDir
	if fold {
		argClean, argReal = strings.ToLower(argClean), strings.ToLower(argReal)
	}
	prefix := argReal
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	var out []Proc
	for _, p := range t.Procs {
		if p.ignored {
			continue
		}
		if p.realCwd != "" && (p.realCwd == argReal || strings.HasPrefix(p.realCwd, prefix)) {
			out = append(out, p)
			continue
		}
		if p.lowArgs != "" && (argsContainsPathFolded(p.lowArgs, argReal) || (argClean != argReal && argsContainsPathFolded(p.lowArgs, argClean))) {
			out = append(out, p)
		}
	}
	return out
}

func argsContainsPathFolded(hay, dir string) bool {
	idx := strings.Index(hay, dir)
	if idx < 0 {
		return false
	}
	if idx > 0 {
		prev := hay[idx-1]
		if prev != ' ' && prev != '\t' && prev != '=' && prev != '"' && prev != '\'' && prev != ':' {
			return false
		}
	}
	end := idx + len(dir)
	if end < len(hay) {
		next := hay[end]
		if next != '/' && next != '\\' && next != ' ' && next != '\t' && next != '"' && next != '\'' && next != ':' && next != ',' {
			return false
		}
	}
	return true
}

func FormatList(ps []Proc, limit int) string {
	if len(ps) == 0 {
		return ""
	}
	if limit <= 0 {
		limit = 3
	}
	seen := map[string]bool{}
	var parts []string
	for _, p := range ps {
		label := fmt.Sprintf("%s (%d)", p.Command, p.PID)
		if seen[label] {
			continue
		}
		seen[label] = true
		parts = append(parts, label)
	}
	if len(parts) <= limit {
		return strings.Join(parts, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(parts[:limit], ", "), len(parts)-limit)
}
