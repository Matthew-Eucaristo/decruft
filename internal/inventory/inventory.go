// Package inventory runs every built-in module in parallel, streams what
// each finds, and makes sure every byte is offered once.
package inventory

import (
	"context"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/module"
	"github.com/Matthew-Eucaristo/decruft/internal/pathx"
)

// Status is where a source is in the scan.
type Status string

const (
	Scanning Status = "scanning"
	Done     Status = "done"
	Failed   Status = "failed"
	Skipped  Status = "skipped"
)

// Source is one module.
type Source struct {
	Name   string        `json:"name"`
	Status Status        `json:"status"`
	Error  string        `json:"error,omitempty"`
	Items  int           `json:"items"`
	Took   time.Duration `json:"took_ms"`
}

// Event reports one finished source.
type Event struct {
	Source   Source
	Items    []item.Item
	Warnings []string
}

// Scanner holds what a scan needs.
type Scanner struct {
	Env     *module.Env
	Modules []module.Module
	Roots   []string
}

// Names lists every source in display order, before any finishes.
func (s *Scanner) Names() []Source {
	out := make([]Source, 0, len(s.Modules))
	for _, m := range s.Modules {
		out = append(out, Source{Name: m.ID, Status: Scanning})
	}
	return out
}

// Start overlaps independent scans with process and workspace discovery.
func (s *Scanner) Start(ctx context.Context) <-chan Event {
	ch := make(chan Event)
	go func() {
		var wg sync.WaitGroup
		startModule := func(m module.Module, env *module.Env) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				start := time.Now()
				r, failure := safeScan(ctx, m, env)
				for i := range r.Items {
					r.Items[i].Seal()
				}
				src := Source{Name: m.ID, Status: Done, Items: len(r.Items), Took: time.Since(start)}
				if failure != "" {
					src.Status, src.Error = Failed, failure
					r.Warnings = append(r.Warnings, failure)
				}
				ch <- Event{Source: src, Items: r.Items, Warnings: r.Warnings}
			}()
		}
		for _, m := range s.Modules {
			if m.Independent {
				env := s.Env
				if env != nil {
					snapshot := *env
					env = &snapshot
				}
				startModule(m, env)
			}
		}
		if s.Env != nil {
			s.Env.Prepare(ctx)
		}
		for _, m := range s.Modules {
			if !m.Independent {
				startModule(m, s.Env)
			}
		}
		wg.Wait()
		close(ch)
	}()
	return ch
}

func safeScan(ctx context.Context, m module.Module, env *module.Env) (r module.Result, failure string) {
	defer func() {
		if p := recover(); p != nil {
			failure = m.Name + ": scan failed unexpectedly; skipped"
		}
	}()
	return m.Scan(ctx, env), ""
}

// Collect runs a whole scan and returns the deduplicated items and dropped count.
func (s *Scanner) Collect(ctx context.Context) ([]Source, []item.Item, []string, int) {
	sources := s.Names()
	var items []item.Item
	var warns []string
	for ev := range s.Start(ctx) {
		for i := range sources {
			if sources[i].Name == ev.Source.Name {
				sources[i] = ev.Source
			}
		}
		items = append(items, ev.Items...)
		warns = append(warns, ev.Warnings...)
	}
	items, dropped := Dedupe(Visible(items))
	Sort(items)
	sort.Strings(warns)
	return sources, items, warns, dropped
}

// Visible drops items with nothing on disk.
func Visible(items []item.Item) []item.Item {
	var out []item.Item
	for _, it := range items {
		if it.Bytes != 0 {
			out = append(out, it)
		}
	}
	return out
}

// DedupeNote explains dropped duplicates.
func DedupeNote(n int) string {
	if n == 1 {
		return "1 overlapping item is shown once"
	}
	return strconv.Itoa(n) + " overlapping items are shown once"
}

// Sort orders items by category, then by what they free, largest first.
func Sort(items []item.Item) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		if a.Size() != b.Size() {
			return a.Size() > b.Size()
		}
		return a.Name < b.Name
	})
}

func rank(it *item.Item) int {
	if it.Source == "worktrees" {
		return 0
	}
	if it.Action.Kind != item.None && (it.Action.Kind != item.Manual || len(it.Action.Argv) > 0) {
		return 0
	}
	return 1
}

var sourcePriority = []string{
	"worktrees", "rust", "node", "flutter", "python", "go", "xcode", "android", "polyglot", "homebrew", "docker", "desktop", "system", "agents",
}

func sourceOrder(source string) int {
	for i, s := range sourcePriority {
		if s == source {
			return i
		}
	}
	return len(sourcePriority)
}

// Dedupe keeps one item for every set of overlapping paths across different
// modules. Worktrees own folders inside them; Rust owns src-tauri/target over
// Node; outer actionable items beat inner items; outer informational items
// outside AI Agents never double-count inner actionable breakdowns.
func Dedupe(items []item.Item) ([]item.Item, int) {
	drop := make([]bool, len(items))
	real := make([]string, len(items))
	for i, it := range items {
		if it.Path != "" {
			real[i] = pathx.Real(it.Path)
		}
	}
	for i := range items {
		for j := i + 1; j < len(items); j++ {
			a, b := &items[i], &items[j]
			if drop[i] || drop[j] || a.Source == b.Source || a.Path == "" || b.Path == "" {
				continue
			}
			aInB, bInA := pathx.SameOrWithin(real[j], real[i]), pathx.SameOrWithin(real[i], real[j])
			if !aInB && !bInA {
				continue
			}
			loser := j
			switch ra, rb := rank(a), rank(b); {
			case ra != rb:
				if ra > rb {
					loser = i
				}
			case aInB && bInA:
				if sourceOrder(a.Source) > sourceOrder(b.Source) {
					loser = i
				}
			case aInB:
				loser = i
			}
			if outer := (loser == i && bInA && !aInB) || (loser == j && aInB && !bInA); outer && rank(&items[loser]) == 1 && items[loser].Category == item.Agents {
				continue
			}
			drop[loser] = true
		}
	}
	var out []item.Item
	for i, it := range items {
		if !drop[i] {
			out = append(out, it)
		}
	}
	return out, len(items) - len(out)
}
