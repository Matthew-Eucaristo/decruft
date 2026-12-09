package item

import (
	"encoding/json"
	"fmt"
)

// Category groups items the way a developer thinks about their machine.
type Category int

const (
	Xcode Category = iota
	Go
	Homebrew
	Python
	Packages
	Containers
	Android
	Node
	Flutter
	Rust
	Worktrees
	Agents
	System
	numCategories
)

// Categories lists every category in display order.
func Categories() []Category {
	out := make([]Category, numCategories)
	for i := range out {
		out[i] = Category(i)
	}
	return out
}

// categoryInfo: each colour stays clearly apart from every other in the
// storage bar and the treemap (TestCategoryColoursAreDistinct). Rust is the
// only red, away from Homebrew's orange and the worktrees' tan.
var categoryInfo = [numCategories]struct {
	key, name, color string
}{
	Xcode:      {"xcode", "Xcode & Apple", "#6E7CF5"},
	Go:         {"go", "Go", "#2EC4B6"},
	Homebrew:   {"homebrew", "Homebrew", "#F59E42"},
	Python:     {"python", "Python & ML", "#2F855A"},
	Packages:   {"packages", "Languages & Caches", "#B48CF2"},
	Containers: {"containers", "Containers & VMs", "#E879B9"},
	Android:    {"android", "Android & JVM", "#8BD346"},
	Node:       {"node", "JS / TS & Node", "#E8C93A"},
	Flutter:    {"flutter", "Flutter & Dart", "#4CC3F2"},
	Rust:       {"rust", "Rust & Cargo", "#D9483B"},
	Worktrees:  {"worktrees", "Git worktrees", "#C9A27A"},
	Agents:     {"agents", "AI agents", "#F27A8A"},
	System:     {"system", "OS & Packages", "#9AA5B1"},
}

func (c Category) valid() bool { return c >= 0 && c < numCategories }

// Key is the stable machine name, used in JSON.
func (c Category) Key() string {
	if !c.valid() {
		return "unknown"
	}
	return categoryInfo[c].key
}

// String is the display name.
func (c Category) String() string {
	if !c.valid() {
		return "Other"
	}
	return categoryInfo[c].name
}

// Color is the category's truecolor hex; terminals with fewer colours get
// the nearest one.
func (c Category) Color() string {
	if !c.valid() {
		return "#888888"
	}
	return categoryInfo[c].color
}

func (c Category) MarshalJSON() ([]byte, error) { return json.Marshal(c.Key()) }

func (c *Category) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	for _, x := range Categories() {
		if x.Key() == s {
			*c = x
			return nil
		}
	}
	return fmt.Errorf("unknown category %q", s)
}
