package module

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/size"
)

// spec describes one item a module offers.
type spec struct {
	source              string
	category            item.Category
	kind                string
	name                string
	path                string   // measured when set
	argv                []string // the official command
	env                 []string
	level               item.Level
	explain             string
	regen               string
	regrows             bool
	upTo                bool
	priority            int
	sharedCompilerCache bool
}

// build turns a spec into a sized, sealed item. An empty or missing
// directory yields ok == false: nothing to offer.
func build(env *Env, s spec, evidence ...string) (item.Item, bool) {
	it, _, ok := buildMeasured(env, s, evidence...)
	return it, ok
}

func buildMeasured(env *Env, s spec, evidence ...string) (item.Item, Measured, bool) {
	var m Measured
	it := item.Item{
		ID:         item.ID(s.source, s.kind+"\x00"+s.path+"\x00"+strings.Join(s.argv, " ")),
		Source:     s.source,
		Category:   s.category,
		Kind:       s.kind,
		Name:       s.name,
		Path:       s.path,
		Bytes:      -1,
		Frees:      -1,
		UpTo:       s.upTo,
		Level:      s.level,
		Action:     item.Action{Kind: item.Command, Argv: s.argv, Env: s.env},
		Explain:    s.explain,
		Regenerate: s.regen,
		Regrows:    s.regrows,
		Priority:   s.priority,
	}
	if it.Level == "" {
		it.Level = item.Safe
	}
	if len(s.argv) == 0 {
		it.Action.Kind = item.Folder
	}
	if s.path != "" {
		m = env.Measure(s.path)
		if m.Missing || m.Bytes == 0 {
			return it, m, false
		}
		it.Bytes, it.Frees = m.Bytes, m.Frees
		if m.Unreadable {
			it.Note = joinNote(it.Note, "part of it could not be read, so the size is a lower bound")
		}
		if s.regrows {
			it.Rebuilt = birth(s.path)
		}
		evidence = append(evidence, identity(s.path))
	}
	protectPath(env, &it, it.Path, m)
	if it.Level == item.Safe {
		classify(&it, s.sharedCompilerCache)
	}
	it.Evidence = evidence
	return it, m, true
}

// identity is a directory's device and inode, so a folder replaced between
// scan and apply is not mistaken for the one the user saw.
func identity(path string) string {
	fi, err := os.Lstat(path)
	if err != nil {
		return "missing"
	}
	dev, ino := size.Identity(fi)
	return fmt.Sprintf("%d:%d:%v", dev, ino, fi.Mode().Type())
}

func protectPath(env *Env, it *item.Item, path string, m Measured) {
	if m.Repo && it.Kind != "git-worktree" {
		it.Add("nested_repository", item.Protected, "Contains a Git checkout that may have local changes.")
	}
	if m.Unreadable {
		it.Add("incomplete_scan", item.Protected, "Some contents could not be checked.")
	}
	if it.Level.Allowed() && path != "" && env.Procs != nil {
		if env.Procs.OpenUnder(path) {
			it.Add("open_files", item.Live, "A process has this directory or a file inside it open.")
		}
		if env.Procs.OpenIncomplete {
			it.Add("incomplete_process_check", item.Protected, "Could not verify open files.")
		}
	}
}

func classify(it *item.Item, sharedCompilerCache bool) {
	switch it.Kind {
	case "go-build-cache", "golangci-lint-cache", "gopls-cache", "browser-cache", "desktop-app-cache", "ruff-global-cache", "matplotlib-cache":
		return
	case "xcode-derived-data":
		if sharedCompilerCache {
			return
		}
		it.Add("project_state", item.Review, "Project build products, indexes and logs may still be needed.")
	case "pnpm-store", "uv-cache":
		it.Add("unknown_prune_size", item.Review, "The tool decides what to prune. The store size is an upper bound and pruning may free nothing.")
	case "node_modules", "python-venv", "dart-tool", "flutter-ios-ephemeral", "gradle-project-build", "next":
		it.Add("project_state", item.Review, "Project files may contain local state or be needed for the next run, even with a lockfile.")
	case "go-mod-cache", "cocoapods-cache", "npm-cache", "pnpm-meta-cache", "npx-cache", "node-gyp-headers", "dotslash-cache", "firebase-cache", "prisma-cache", "pkg-cache", "pip-cache", "hf-prune":
		it.Add("download_required", item.Review, "Restoring these downloads can require network access, credentials or a version that is no longer available.")
	default:
		it.Add("verify_recovery", item.Review, "Local recovery without losing state has not been verified.")
	}
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

// parseSize reads sizes such as "373.3MB", "1.2GB (50%)", "512kB" or
// "4.0 KiB". It returns -1 when it cannot.
func parseSize(s string) int64 {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "("); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	s = strings.ReplaceAll(s, ",", "")
	i := 0
	for i < len(s) && (s[i] == '.' || (s[i] >= '0' && s[i] <= '9')) {
		i++
	}
	n, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return -1
	}
	unit := strings.ToUpper(strings.TrimSpace(s[i:]))
	mult := map[string]float64{
		"": 1, "B": 1,
		"KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
		"K": 1e3, "M": 1e6, "G": 1e9, "T": 1e12,
		"KIB": 1 << 10, "MIB": 1 << 20, "GIB": 1 << 30, "TIB": 1 << 40,
	}
	m, ok := mult[unit]
	if !ok {
		return -1
	}
	return int64(n * m)
}

func separateCaches(parent *item.Item, caches []item.Item, reason string) []item.Item {
	if len(caches) == 0 {
		return nil
	}
	parent.Add("project_remainder", item.Protected, reason)
	parent.Action = item.Action{Kind: item.None, How: "Only the separately listed caches can be selected."}
	var bytes, frees int64
	for _, it := range caches {
		bytes += it.Bytes
		frees += it.Frees
	}
	if bytes > parent.Bytes || frees > parent.Frees || bytes-frees > parent.Bytes-parent.Frees {
		parent.Add("size_changed", item.Protected, "Project contents changed during measurement. Scan again.")
		return nil
	}
	parent.Bytes -= bytes
	parent.Frees -= frees
	parent.Note = joinNote(parent.Note, "excludes the separately listed caches")
	return caches
}
