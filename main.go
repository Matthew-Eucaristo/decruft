// Command decruft shows everything a developer's machine accumulates across
// languages, frameworks, SDKs, caches, containers and worktrees, and reclaims
// it safely on macOS, Linux and Windows. Run `decruft -h` for usage.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"github.com/Matthew-Eucaristo/decruft/internal/act"
	"github.com/Matthew-Eucaristo/decruft/internal/disk"
	"github.com/Matthew-Eucaristo/decruft/internal/format"
	"github.com/Matthew-Eucaristo/decruft/internal/inventory"
	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/module"
	"github.com/Matthew-Eucaristo/decruft/internal/report"
	"github.com/Matthew-Eucaristo/decruft/internal/ui"
)

var version = ""

const usage = `decruft - see and reclaim what a developer's machine accumulates.

Usage:
  decruft [flags] [root...]     project roots to scan (default: ~/dev or common dev folders)

Interactive by default. Safe folders, which their tools rebuild, are deleted;
review folders go to the Trash unless --permanent, and a retired worktree
always does, with a git rescue bundle. Caches use each tool's official command
when available. Live processes are detected so active builds and caches are
never touched. --list, --json and --dry-run never change anything.

Flags:
`

const (
	exitUsage   = 2
	exitRefused = 3
	exitPartial = 4
)

type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit %d", e.code) }

func main() {
	if _, set := os.LookupEnv("GOGC"); !set {
		debug.SetGCPercent(35)
	}
	err := run(os.Args[1:], os.Stdout, os.Stderr)
	var ee exitError
	switch {
	case errors.As(err, &ee):
		os.Exit(ee.code)
	case errors.Is(err, errUsage):
		os.Exit(exitUsage)
	case err != nil:
		fmt.Fprintln(os.Stderr, "decruft:", err)
		os.Exit(1)
	}
}

var errUsage = errors.New("usage")

type deps struct {
	env    *module.Env
	run    func(ctx context.Context, extra []string, argv []string) error
	free   func(string) int64
	disk   func(ctx context.Context, home string) disk.Info
	tty    bool
	modset []module.Module
}

func systemDeps() deps {
	env := module.System()
	return deps{
		env:    env,
		run:    act.RunCommand,
		free:   disk.Free,
		disk:   disk.Read,
		tty:    term.IsTerminal(os.Stdout.Fd()) && term.IsTerminal(os.Stdin.Fd()),
		modset: module.All(),
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	return runWith(args, stdout, stderr, systemDeps())
}

func runWith(args []string, stdout, stderr io.Writer, d deps) error {
	flags := flag.NewFlagSet("decruft", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var (
		dryRun    = flags.Bool("dry-run", false, "never change anything; show what would be freed")
		permanent = flags.Bool("permanent", false, "also delete review folders instead of moving them to the Trash (retired worktrees still go there)")
		jsonOut   = flags.Bool("json", false, "print the scan as JSON and exit (never changes anything)")
		list      = flags.Bool("list", false, "print the scan as a table and exit (default when not a terminal)")
		yes       = flags.Bool("yes", false, "non-interactive: clean safe items with positive estimates (review and live items are never included)")
		showVer   = flags.Bool("version", false, "print version")
	)
	only := map[string]bool{}
	flags.Func("only", "clean one safe fingerprint from --json (repeatable, use --dry-run to preview)", func(fp string) error {
		if fp == "" || only[fp] {
			return errors.New("expected a nonempty, unique fingerprint")
		}
		only[fp] = true
		return nil
	})
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), usage)
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return errUsage
	}
	if *showVer {
		fmt.Fprintln(stdout, "decruft", buildVersion())
		return nil
	}
	if len(only) > 0 && (*yes || *permanent || *jsonOut || *list) {
		fmt.Fprintln(stderr, "decruft: --only cannot be combined with --yes, --permanent, --json or --list")
		return errUsage
	}
	if *dryRun && *permanent {
		fmt.Fprintln(stderr, "decruft: --dry-run and --permanent are mutually exclusive")
		return errUsage
	}
	var roots []string
	for _, r := range flags.Args() {
		abs, err := filepath.Abs(r)
		if err != nil {
			return err
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", r)
		}
		roots = append(roots, abs)
	}

	d.env.Roots = roots
	scanner := &inventory.Scanner{Env: d.env, Modules: d.modset, Roots: roots}
	mode := act.Default
	switch {
	case *dryRun:
		mode = act.DryRun
	case *permanent:
		mode = act.Permanent
	}
	exec := &act.Executor{Mode: mode, Home: d.env.Home, Env: d.env, Modules: d.modset, Run: d.run, Free: d.free}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch {
	case *jsonOut || *list || (!d.tty && !*yes && len(only) == 0):
		s := collect(ctx, scanner, d)
		if *jsonOut {
			return report.JSON(stdout, s)
		}
		report.List(stdout, s)
		return nil
	case *yes || len(only) > 0:
		return cleanSafe(ctx, stdout, scanner, exec, d, only)
	}

	m := ui.New(ui.Options{Scanner: scanner, Exec: exec, Home: d.env.Home, Version: buildVersion(), Disk: d.disk})
	_, err := tea.NewProgram(m).Run()
	m.Receipt().Print(stdout)
	return err
}

func collect(ctx context.Context, sc *inventory.Scanner, d deps) report.Scan {
	volume := make(chan disk.Info, 1)
	go func() { volume <- d.disk(ctx, d.env.Home) }()
	sources, items, warns, dupes := sc.Collect(ctx)
	return report.Scan{Disk: <-volume, Sources: sources, Items: items, Warnings: warns, Dupes: dupes,
		Home: d.env.Home, Version: buildVersion()}
}

func cleanSafe(ctx context.Context, w io.Writer, sc *inventory.Scanner, ex *act.Executor, d deps, only map[string]bool) error {
	start := time.Now()
	_, items, warns, _ := sc.Collect(ctx)
	for _, warn := range warns {
		fmt.Fprintln(w, "warning: "+warn)
	}
	var pick []item.Item
	for _, it := range items {
		if !it.Auto() || len(only) > 0 && !only[it.Fingerprint] {
			continue
		}
		pick = append(pick, it)
		if len(only) > 0 {
			only[it.Fingerprint] = false
		}
	}
	for fp, missing := range only {
		if missing {
			fmt.Fprintf(w, "Refused: %q is missing, changed or no longer safe. Nothing changed.\n", fp)
			return exitError{exitRefused}
		}
	}
	if len(pick) == 0 {
		fmt.Fprintln(w, "Nothing safe to clean.")
		return nil
	}
	r := report.Receipt{Before: d.free(d.env.Home)}
	for _, st := range act.Plan(pick) {
		for _, o := range ex.Do(ctx, st) {
			fmt.Fprintf(w, "%-10s %9s  %s\n", o.How, format.Bytes(o.Counted()), o.Name)
			r.Outcomes = append(r.Outcomes, o)
		}
		for _, it := range st.Items {
			r.Regrows = r.Regrows || it.Regrows
		}
	}
	r.After, r.Took = d.free(d.env.Home), time.Since(start)
	fmt.Fprintln(w)
	r.Print(w)
	_, _, _, _, refused, failed, _ := r.Buckets()
	switch {
	case len(failed) > 0:
		return exitError{exitPartial}
	case len(refused) > 0:
		return exitError{exitRefused}
	}
	return nil
}

func buildVersion() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}
