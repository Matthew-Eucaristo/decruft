// Package module holds decruft's built-in modules: areas of a developer's
// machine that have one official cleanup command (go clean, brew cleanup,
// xcrun simctl, pod cache clean, uv cache prune, docker system prune …).
// Modules only read during a scan; the act package runs what they return.
package module

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/size"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

// Env is everything a module may touch, so tests can replace the machine.
type Env struct {
	Home   string
	OS     string
	Getenv func(string) string
	// LookPath finds an executable on PATH.
	LookPath func(string) (string, error)
	// Output runs a read-only command and returns its stdout.
	Output func(ctx context.Context, extraEnv []string, argv ...string) ([]byte, error)
	// Running reports whether a process with this exact name runs.
	Running func(name string) bool
	// Measure sizes a tree: on disk, and what removing it frees now.
	Measure func(path string) Measured
	// Roots are the project folders given on the command line; empty means ~/dev (or common dev roots).
	Roots []string
	// Procs is the shared process snapshot for this scan (nil falls back to Running).
	Procs *procs.Table
	// Workspace is the shared project intelligence graph built once per scan.
	Workspace *workspace.Index
	// Now returns the current time; nil defaults to time.Now.
	Now func() time.Time
	// CheckPath and CheckKind narrow a pre-action re-scan in act.check() so
	// unrelated expensive probes (like walking other projects' node_modules)
	// are skipped while the target item is still freshly verified.
	CheckPath string
	CheckKind string
}

func (e *Env) Clock() time.Time {
	if e != nil && e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Env) Prepare(ctx context.Context) {
	if e == nil {
		return
	}
	if e.Procs == nil && e.Running == nil {
		done := make(chan *procs.Table, 1)
		go func() { done <- procs.Snapshot() }()
		defer func() { e.Procs = <-done }()
	}
	if e.Workspace == nil {
		var fndk string
		if e.LookPath != nil {
			fndk = flutterNDK(e)
		}
		e.Workspace = workspace.Scan(ctx, e.Home, e.Roots, fndk)
	}
}

func (e *Env) RefreshProcs() {
	if e == nil {
		return
	}
	e.Procs = procs.Snapshot()
}

func (e *Env) AnyRunning(names ...string) []procs.Proc {
	if e == nil {
		return nil
	}
	if e.Procs != nil {
		return e.Procs.Matching(names...)
	}
	if e.Running != nil {
		var out []procs.Proc
		for _, n := range names {
			if e.Running(n) {
				out = append(out, procs.Proc{Command: n})
			}
		}
		return out
	}
	return nil
}

func (e *Env) ProcsInside(dir string) []procs.Proc {
	if e == nil || e.Procs == nil {
		return nil
	}
	return e.Procs.Inside(dir)
}

func (e *Env) IsRunning(names ...string) bool {
	return len(e.AnyRunning(names...)) > 0
}

// Measured is a sized tree.
type Measured struct {
	Bytes, Frees int64
	Newest       time.Time
	Repo         bool
	Unreadable   bool // part of it could not be read; sizes are a lower bound
	Missing      bool
}

// System is the real machine.
func System() *Env {
	home, _ := os.UserHomeDir()
	return &Env{
		Home:     home,
		OS:       runtime.GOOS,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		Output:   systemOutput(),
		Measure:  measure,
	}
}

// Quiet is added to every command decruft runs or reads, so tools do not
// update themselves, phone home or prompt.
var Quiet = []string{
	"HOMEBREW_NO_AUTO_UPDATE=1", "HOMEBREW_NO_ENV_HINTS=1", "HOMEBREW_NO_INSTALL_CLEANUP=1",
	"HOMEBREW_NO_ANALYTICS=1", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8", "NO_COLOR=1",
	"DOCKER_CLI_HINTS=false", "PIP_DISABLE_PIP_VERSION_CHECK=1", "PIP_NO_INPUT=1",
	"HF_HUB_OFFLINE=1", "HF_HUB_DISABLE_UPDATE_CHECK=1", "HF_HUB_DISABLE_TELEMETRY=1",
}

// readTimeout bounds a read-only command whose caller set no deadline, so
// one stuck tool (a Docker daemon that does not answer) cannot hold the
// scan. A command that walks the disk sets its own, longer deadline.
const readTimeout = 30 * time.Second

// WaitDelay is how long a command's children (a daemon it started) may keep
// its output open after it exits or times out. A command that exited 0 still
// succeeded when they outlive it.
const WaitDelay = 5 * time.Second

func systemOutput() func(context.Context, []string, ...string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return output
	}
	heavy := make(chan struct{}, 1)
	return func(ctx context.Context, extra []string, argv ...string) ([]byte, error) {
		switch filepath.Base(argv[0]) {
		case "brew", "pip", "pip3", "npm", "yarn", "uv":
			select {
			case heavy <- struct{}{}:
				defer func() { <-heavy }()
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return output(ctx, extra, argv...)
	}
}

func output(ctx context.Context, extra []string, argv ...string) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, readTimeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Env = append(append(os.Environ(), Quiet...), extra...)
	cmd.Stdin = nil
	cmd.WaitDelay = WaitDelay
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil {
		if ctx.Err() != nil {
			return out, fmt.Errorf("%s: %w", argv[0], ctx.Err())
		}
		msg := strings.TrimSpace(stderr.String())
		if i := strings.IndexByte(msg, '\n'); i > 0 {
			msg = msg[:i]
		}
		if msg != "" {
			return out, fmt.Errorf("%s: %s", filepath.Base(argv[0]), msg)
		}
		return out, fmt.Errorf("%s: %w", filepath.Base(argv[0]), err)
	}
	return out, nil
}

func measure(path string) Measured {
	if _, err := os.Lstat(path); err != nil {
		return Measured{Bytes: 0, Frees: 0, Missing: errors.Is(err, os.ErrNotExist)}
	}
	opts := size.Options{CheckClones: runtime.GOOS == "darwin"}
	if filepath.Base(path) == "node_modules" {
		opts.SkipNewestRoot = func(rel string) bool {
			return rel == ".cache" || rel == ".vite"
		}
	}
	r := size.Measure(path, opts)
	return Measured{Bytes: r.Size.Allocated, Frees: r.Size.Exclusive(), Newest: r.Newest, Repo: r.Repo, Unreadable: r.Unreadable > 0}
}

// Module is one built-in area.
type Module struct {
	Independent bool
	ID          string
	Name        string
	Scan        func(ctx context.Context, env *Env) Result
}

// Result is what a module found.
type Result struct {
	Items    []item.Item
	Warnings []string
}

// isDir reports whether path is a directory (not a symlink to one).
func isDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

// subdirs lists the directories directly inside dir, skipping symlinks.
func subdirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && e.Type()&os.ModeSymlink == 0 {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

// firstLine is the first non-empty line of b, trimmed.
func firstLine(b []byte) string {
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
