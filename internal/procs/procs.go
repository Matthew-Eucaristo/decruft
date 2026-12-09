package procs

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/pathx"
)

type Proc struct {
	PID     int
	Command string
	Args    string
	Cwd     string
}

type Table struct {
	Procs    []Proc
	CwdKnown bool
	SelfPID  int
}

func Snapshot() *Table {
	t := snapshotOS()
	if t.SelfPID == 0 {
		t.SelfPID = os.Getpid()
	}
	return t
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

func (t *Table) ignored(p Proc) bool {
	if p.PID == t.selfPID() {
		return true
	}
	if t.SelfPID == 0 || t.SelfPID == os.Getpid() {
		if p.PID == os.Getppid() && normCmd(p.Command) == "go" && strings.Contains(p.Args, " run ") {
			return true
		}
	}
	return false
}

func (t *Table) Matching(names ...string) []Proc {
	if t == nil || len(names) == 0 {
		return nil
	}
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[normCmd(n)] = true
	}
	var out []Proc
	for _, p := range t.Procs {
		if t.ignored(p) {
			continue
		}
		if want[normCmd(p.Command)] {
			out = append(out, p)
		}
	}
	return out
}

func (t *Table) MatchingArgs(cmdNames []string, argNeedles ...string) []Proc {
	if t == nil || len(argNeedles) == 0 {
		return nil
	}
	var want map[string]bool
	if len(cmdNames) > 0 {
		want = make(map[string]bool, len(cmdNames))
		for _, n := range cmdNames {
			want[normCmd(n)] = true
		}
	}
	var out []Proc
	for _, p := range t.Procs {
		if t.ignored(p) || p.Args == "" {
			continue
		}
		if want != nil && !want[normCmd(p.Command)] {
			continue
		}
		low := strings.ToLower(p.Args)
		for _, needle := range argNeedles {
			if strings.Contains(low, strings.ToLower(needle)) {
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
	cleanDir := filepath.Clean(dir)
	realDir := pathx.Real(dir)
	fold := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	argClean, argReal := cleanDir, realDir
	if fold {
		argClean, argReal = strings.ToLower(argClean), strings.ToLower(argReal)
	}
	var out []Proc
	for _, p := range t.Procs {
		if t.ignored(p) {
			continue
		}
		if p.Cwd != "" && pathx.SameOrWithin(realDir, pathx.Real(p.Cwd)) {
			out = append(out, p)
			continue
		}
		if p.Args != "" && (argsContainsPath(p.Args, argReal, fold) || (argClean != argReal && argsContainsPath(p.Args, argClean, fold))) {
			out = append(out, p)
		}
	}
	return out
}

func argsContainsPath(args, dir string, fold bool) bool {
	hay := args
	if fold {
		hay = strings.ToLower(hay)
	}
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
