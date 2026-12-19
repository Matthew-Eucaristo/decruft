package item

import (
	"encoding/json"
	"testing"

	"github.com/lucasb-eyer/go-colorful"
)

func TestParseLevelFailsClosed(t *testing.T) {
	for in, want := range map[string]Level{"safe": Safe, "review": Review, "caution": Review, "live": Live, "protected": Protected, "": Protected, "yolo": Protected} {
		if got := ParseLevel(in); got != want {
			t.Errorf("%q → %s, want %s", in, got, want)
		}
	}
}

func TestSelectable(t *testing.T) {
	cases := []struct {
		l    Level
		k    Kind
		want bool
	}{
		{Safe, Command, true}, {Review, Folder, true}, {Review, Retire, true},
		{Protected, Command, false}, {Live, Folder, false},
		{Safe, Manual, false}, {Safe, None, false},
	}
	for _, c := range cases {
		it := Item{Level: c.l, Action: Action{Kind: c.k}}
		if it.Selectable() != c.want {
			t.Errorf("%s/%s: %v", c.l, c.k, !c.want)
		}
	}
}

func TestAddKeepsTheStrictestLevel(t *testing.T) {
	it := Item{Level: Safe}
	it.Add("a", Review, "")
	it.Add("b", Safe, "")
	if it.Level != Review {
		t.Fatal(it.Level)
	}
	it.Add("c", Live, "")
	if it.Level != Live || !it.Has("b") || it.Has("z") {
		t.Fatal(it)
	}
}

func TestCommandLine(t *testing.T) {
	a := Action{Argv: []string{"/opt/homebrew/bin/sdkmanager", "--uninstall", "ndk;27.0", "it's"}}
	if got := a.CommandLine(); got != `/opt/homebrew/bin/sdkmanager --uninstall 'ndk;27.0' 'it'\''s'` {
		t.Fatal(got)
	}
	if got := a.Display(); got != `sdkmanager --uninstall 'ndk;27.0' 'it'\''s'` {
		t.Fatal(got)
	}
}

func TestSealIgnoresSizeButNotState(t *testing.T) {
	a := Item{ID: "x", Level: Safe, Bytes: 1, Action: Action{Kind: Command, Argv: []string{"go"}}}
	a.Seal()
	b := a
	b.Bytes = 99
	b.Seal()
	if a.Fingerprint != b.Fingerprint {
		t.Fatal("size changed the fingerprint")
	}
	b.Level = Live
	b.Seal()
	c := a
	c.Evidence = []string{"other inode"}
	c.Seal()
	if a.Fingerprint == b.Fingerprint || a.Fingerprint == c.Fingerprint {
		t.Fatal("state must change the fingerprint")
	}
}

func TestCategoriesAreComplete(t *testing.T) {
	keys, names, colours := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range Categories() {
		if c.Key() == "unknown" || c.String() == "Other" || keys[c.Key()] || names[c.String()] || colours[c.Color()] {
			t.Fatalf("category %d: missing or duplicate key, name or colour", c)
		}
		keys[c.Key()], names[c.String()], colours[c.Color()] = true, true, true
		b, err := json.Marshal(c)
		var back Category
		if err != nil || json.Unmarshal(b, &back) != nil || back != c {
			t.Fatalf("%s does not round-trip through JSON: %s", c, b)
		}
	}
	if Rust.Key() != "rust" || Rust.String() != "Rust & Cargo" {
		t.Fatalf("%q %q", Rust.Key(), Rust.String())
	}
}

// Every category keeps its own hue in the storage bar and the treemap: no
// two colours closer than CIEDE2000 12 (the distance between Homebrew's
// orange and the worktrees' tan, the closest pair by design).
func TestCategoryColoursAreDistinct(t *testing.T) {
	cats := Categories()
	for i, a := range cats {
		ca, err := colorful.Hex(a.Color())
		if err != nil {
			t.Fatal(a, err)
		}
		for _, b := range cats[i+1:] {
			cb, _ := colorful.Hex(b.Color())
			if d := ca.DistanceCIEDE2000(cb); d < 0.12 {
				t.Errorf("%s %s and %s %s are too close (ΔE %.1f)", a, a.Color(), b, b.Color(), d*100)
			}
		}
	}
}

func TestAutoSkipsWhatFreesNothing(t *testing.T) {
	mk := func(l Level, frees int64) Item {
		return Item{Level: l, Bytes: 1e9, Frees: frees, Action: Action{Kind: Folder}}
	}
	for _, c := range []struct {
		it   Item
		want bool
	}{{mk(Safe, 1e9), true}, {mk(Safe, -1), true}, {mk(Safe, 0), false}, {Item{Level: Safe, Bytes: -1, Frees: -1, Action: Action{Kind: Command}}, false}, {mk(Review, 1e9), false}} {
		if c.it.Auto() != c.want {
			t.Errorf("%+v: Auto() = %v", c.it, !c.want)
		}
	}
}

func TestCommandEnvironmentIsVisibleAndSealed(t *testing.T) {
	it := Item{Action: Action{Kind: Command, Argv: []string{"/bin/brew", "cleanup", "--prune=all"}}}
	it.Seal()
	before := it.Fingerprint
	it.Action.Env = []string{"HOMEBREW_NO_AUTOREMOVE=1"}
	it.Seal()
	if it.Fingerprint == before || it.Action.Display() != "HOMEBREW_NO_AUTOREMOVE=1 brew cleanup --prune=all" {
		t.Fatalf("%+v", it)
	}
}
