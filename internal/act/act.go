// Package act carries out a plan, one step at a time: each item is re-read
// and must match what the user saw, then its official command runs, its folder
// is removed, or its git worktree is retired with a rescue bundle. Free space
// is measured before and after every step.
package act

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/format"
	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/module"
	"github.com/Matthew-Eucaristo/decruft/internal/pathx"
	"github.com/Matthew-Eucaristo/decruft/internal/trash"
)

type Mode int

const (
	Default Mode = iota
	DryRun
	Permanent
)

func (m Mode) ToTrash(it *item.Item) bool {
	return it.Action.Kind == item.Retire || (it.Action.Kind == item.Folder && it.Level != item.Safe && m != Permanent)
}

type How string

const (
	Trashed How = "trashed"
	Deleted How = "deleted"
	Freed   How = "freed"
	Dry     How = "dry_run"
	Refused How = "refused"
	Failed  How = "failed"
)

type Outcome struct {
	ID       string        `json:"id"`
	Name     string        `json:"name"`
	Source   string        `json:"source"`
	Category item.Category `json:"category"`
	How      How           `json:"how"`
	Kind     item.Kind     `json:"kind"`
	What     string        `json:"what"`
	Estimate int64         `json:"estimated_bytes"`
	Freed    int64         `json:"freed_bytes_measured"`
	Error    string        `json:"error,omitempty"`
	Claimed  bool          `json:"claimed_not_freed,omitempty"`
	UpTo     bool          `json:"estimate_is_ceiling,omitempty"`
}

func (o Outcome) Counted() int64 {
	if !o.UpTo || o.How != Freed {
		return o.Estimate
	}
	return min(max(o.Freed, 0), o.Estimate)
}

type Step struct {
	Items []item.Item
}

type Executor struct {
	Mode        Mode
	Home        string
	Env         *module.Env
	Modules     []module.Module
	Run         func(ctx context.Context, extraEnv []string, argv []string) error
	Free        func(path string) int64
	MoveToTrash func(path string) error
}

func Plan(items []item.Item) []Step {
	ordered := append([]item.Item(nil), items...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Priority < ordered[j].Priority })
	steps := make([]Step, 0, len(ordered))
	for _, it := range ordered {
		steps = append(steps, Step{Items: []item.Item{it}})
	}
	return steps
}

func (e *Executor) Do(ctx context.Context, s Step) []Outcome {
	return []Outcome{e.one(ctx, s.Items[0])}
}

func outcome(it item.Item, how How) Outcome {
	o := Outcome{ID: it.ID, Name: it.Name, Source: it.Source, Category: it.Category, How: how, Kind: it.Action.Kind,
		Estimate: max(it.Size(), 0), Freed: -1, UpTo: it.UpTo}
	switch {
	case len(it.Action.Argv) > 0:
		o.What = it.Action.CommandLine()
	case it.Path != "":
		o.What = it.Path
	}
	return o
}

func refuse(it item.Item, why string) Outcome {
	o := outcome(it, Refused)
	o.Error = why
	return o
}

func allowed(it item.Item) string {
	if !it.Selectable() || (it.Action.Kind != item.Command && it.Action.Kind != item.Folder && it.Action.Kind != item.Retire) {
		return "decruft does not act on this item (" + string(it.Level) + ", " + string(it.Action.Kind) + ")"
	}
	if it.Action.Kind == item.Command && (len(it.Action.Argv) == 0 || filepath.Base(it.Action.Argv[0]) == "sudo") {
		return "commands that need sudo are shown, never run"
	}
	if it.Action.Kind == item.Retire && (it.Action.Retire == nil || it.Action.Retire.MainRepo == "") {
		return "worktree retirement requires a main repository"
	}
	return ""
}

func (e *Executor) check(ctx context.Context, it item.Item) (item.Item, string) {
	if why := allowed(it); why != "" {
		return it, why
	}
	var mod *module.Module
	for i := range e.Modules {
		if e.Modules[i].ID == it.Source {
			mod = &e.Modules[i]
		}
	}
	if mod == nil {
		return it, "no module " + it.Source
	}
	env := *e.Env
	env.CheckPath = it.Path
	env.CheckKind = it.Kind
	if env.Running == nil && env.OS != "test" {
		e.Env.RefreshProcs()
		env.Procs = e.Env.Procs
	}
	measure := env.Measure
	env.Measure = func(p string) module.Measured {
		parent := (it.Kind == "xcode-project-modules" || it.Kind == "webpack-cache") && pathx.Within(p, it.Path)
		child := (it.Kind == "go-build-cache" || it.Kind == "pip-cache") && filepath.Dir(p) == it.Path
		if measure != nil && (p == it.Path || parent || child) {
			return measure(p)
		}
		if _, err := os.Lstat(p); err != nil {
			return module.Measured{Missing: true}
		}
		return module.Measured{Bytes: 1, Frees: 1}
	}
	for _, fresh := range mod.Scan(ctx, &env).Items {
		fresh.Seal()
		if fresh.ID != it.ID {
			continue
		}
		if fresh.Fingerprint != it.Fingerprint {
			if !fresh.Level.Allowed() && len(fresh.Reasons) > 0 {
				return it, "changed since the scan: " + fresh.Reasons[len(fresh.Reasons)-1].Detail
			}
			return it, "changed since the scan; scan again"
		}
		if why := allowed(fresh); why != "" {
			return it, why
		}
		return fresh, ""
	}
	return it, "no longer there"
}

func (e *Executor) one(ctx context.Context, it item.Item) Outcome {
	if ctx.Err() != nil {
		return refuse(it, "cancelled")
	}
	fresh, why := e.check(ctx, it)
	if why != "" {
		return refuse(it, why)
	}
	fresh.Bytes, fresh.Frees = it.Bytes, it.Frees
	it = fresh
	if it.Action.Kind == item.Folder || it.Action.Kind == item.Retire {
		if err := e.guard(it.Path); err != nil {
			return refuse(it, err.Error())
		}
	}
	if e.Mode == DryRun {
		return outcome(it, Dry)
	}
	before := e.Free(e.Home)
	var o Outcome
	switch it.Action.Kind {
	case item.Command:
		o = outcome(it, Freed)
		if err := e.Run(ctx, it.Action.Env, it.Action.Argv); err != nil {
			o.How, o.Error = Failed, err.Error()
		}
	case item.Folder:
		o = outcome(it, Deleted)
		var err error
		switch {
		case !e.Mode.ToTrash(&it):
			err = removeTree(it.Path)
		case e.MoveToTrash != nil:
			o.How, err = Trashed, e.MoveToTrash(it.Path)
		default:
			o.How, err = Trashed, trash.Move(it.Path)
		}
		if err != nil {
			o.How, o.Error = Failed, err.Error()
		}
	case item.Retire:
		o = outcome(it, Trashed)
		if err := e.retireWorktree(ctx, it); err != nil {
			o.How, o.Error = Failed, err.Error()
		}
	}
	if after := e.Free(e.Home); before >= 0 && after >= 0 {
		o.Freed = after - before
	}
	if o.How == Failed && o.Freed > 10e6 {
		if strings.Contains(strings.ToLower(o.Error), "permission denied") {
			o.Error += fmt.Sprintf(" (freed %s before failing; contains root-owned or read-only files)", format.Bytes(o.Freed))
		} else {
			o.Error += fmt.Sprintf(" (freed %s before failing; another process may be writing here)", format.Bytes(o.Freed))
		}
	}
	if o.How == Freed && !o.UpTo && o.Estimate > 50e6 && o.Freed >= 0 && o.Freed < o.Estimate/10 {
		o.Claimed = true
	}
	return o
}

func (e *Executor) retireWorktree(ctx context.Context, it item.Item) error {
	spec := it.Action.Retire
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return err
	}
	bundle := filepath.Join(it.Path, ".decruft-rescue.bundle")
	if _, err := os.Lstat(bundle); err == nil {
		return fmt.Errorf("rescue bundle already exists: %s", bundle)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := e.Run(ctx, nil, []string{gitBin, "-C", it.Path, "bundle", "create", bundle, "HEAD"}); err != nil {
		return fmt.Errorf("create rescue bundle: %w", err)
	}
	if err := e.Run(ctx, nil, []string{gitBin, "-C", it.Path, "bundle", "verify", bundle}); err != nil {
		return fmt.Errorf("verify rescue bundle: %w", err)
	}
	if e.MoveToTrash != nil {
		err = e.MoveToTrash(it.Path)
	} else {
		err = trash.Move(it.Path)
	}
	if err != nil {
		return err
	}
	if err := e.Run(ctx, nil, []string{gitBin, "-C", spec.MainRepo, "worktree", "prune"}); err != nil {
		return fmt.Errorf("worktree moved to Trash but git worktree prune failed: %w", err)
	}
	return nil
}

func removeTree(path string) error {
	err := os.RemoveAll(path)
	if err == nil {
		return nil
	}
	_ = filepath.WalkDir(path, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			_ = os.Chmod(p, 0o700)
		} else {
			_ = os.Chmod(p, 0o600)
		}
		return nil
	})
	return os.RemoveAll(path)
}

var allowedDepth2CacheRoots = map[string]bool{
	".cache": true, ".m2": true, ".ivy2": true, ".gradle": true,
	".keras": true, ".hex": true, ".conan2": true, ".cabal": true,
	".opam": true, ".julia": true, ".npm": true, ".cargo": true,
	".rustup": true, ".nuget": true, "scoop": true, ".arduino15": true,
}

func (e *Executor) guard(path string) error {
	if path == "" || !filepath.IsAbs(path) {
		return errors.New("not an absolute path")
	}
	if e.Home == "" || !pathx.Within(e.Home, path) {
		return errors.New("outside the home folder")
	}
	rel, err := filepath.Rel(e.Home, path)
	if err != nil {
		return errors.New("too close to the home folder to remove")
	}
	parts := strings.Split(rel, string(filepath.Separator))
	if len(parts) < 2 || (len(parts) == 2 && !allowedDepth2CacheRoots[parts[0]]) {
		return errors.New("too close to the home folder to remove")
	}
	home, err := filepath.EvalSymlinks(e.Home)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	if !pathx.Same(parent, filepath.Join(home, filepath.Dir(rel))) {
		return errors.New("a parent folder is a symlink")
	}
	fi, err := os.Lstat(path)
	switch {
	case err != nil:
		return errors.New("no longer there")
	case fi.Mode()&os.ModeSymlink != 0:
		return errors.New("is a symlink")
	case !fi.IsDir():
		return errors.New("not a folder")
	}
	return nil
}

func RunCommand(ctx context.Context, extra []string, argv []string) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(append(os.Environ(), module.Quiet...), extra...)
	cmd.WaitDelay = module.WaitDelay
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		if tail := lastLines(out.String(), 2); tail != "" {
			return fmt.Errorf("%s: %s", filepath.Base(argv[0]), tail)
		}
		return fmt.Errorf("%s: %w", filepath.Base(argv[0]), err)
	}
	return nil
}

func lastLines(s string, n int) string {
	var lines []string
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	out := []rune(strings.Join(lines[max(len(lines)-n, 0):], " / "))
	if len(out) > maxErrLine {
		out = append(out[:maxErrLine-1], '…')
	}
	return string(out)
}

const maxErrLine = 300
