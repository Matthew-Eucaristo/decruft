package act

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/family"
	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/module"
)

// machine is a fake home with one folder per test item and a module that
// offers them, like a real built-in module does.
type machine struct {
	home    string
	free    int64
	ran     [][]string
	trashed []string
	items   func(home string) []item.Item
}

func (mc *machine) env() *module.Env {
	return &module.Env{
		Home: mc.home, OS: "test", Getenv: func(string) string { return "" },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
		Running:  func(string) bool { return false },
		Measure: func(p string) module.Measured {
			if _, err := os.Lstat(p); err != nil {
				return module.Measured{Missing: true}
			}
			return module.Measured{Bytes: 1e9, Frees: 1e9}
		},
	}
}

func (mc *machine) executor(mode Mode) *Executor {
	mods := []module.Module{{ID: "test", Scan: func(_ context.Context, env *module.Env) module.Result {
		var r module.Result
		for _, it := range mc.items(env.Home) {
			if it.Path != "" && env.Measure(it.Path).Missing {
				continue
			}
			r.Items = append(r.Items, it)
		}
		return r
	}}}
	return &Executor{Mode: mode, Home: mc.home, Env: mc.env(), Modules: mods,
		Run: func(_ context.Context, _ []string, argv []string) error {
			mc.ran = append(mc.ran, argv)
			mc.free += 1e9
			return nil
		},
		Free:        func(string) int64 { return mc.free },
		MoveToTrash: func(p string) error { mc.trashed = append(mc.trashed, p); return nil },
	}
}

func newMachine(t *testing.T) *machine {
	home := t.TempDir()
	for _, d := range []string{"Library/Caches/a", "Library/Caches/b", "Library/Developer/Xcode/DerivedData/App-x"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mc := &machine{home: home, free: 5e9}
	mc.items = func(home string) []item.Item {
		cmd := item.Item{ID: "cmd", Source: "test", Kind: "cache", Name: "cache", Path: filepath.Join(home, "Library/Caches/a"),
			Bytes: 1e9, Frees: 1e9, Level: item.Safe, Action: item.Action{Kind: item.Command, Argv: []string{"/bin/tool", "clean"}}}
		dd := item.Item{ID: "dd", Source: "test", Kind: "derived", Name: "DerivedData", Path: filepath.Join(home, "Library/Developer/Xcode/DerivedData/App-x"),
			Bytes: 1e9, Frees: 1e9, Level: item.Safe, Action: item.Action{Kind: item.Folder}}
		sudo := item.Item{ID: "sudo", Source: "test", Kind: "apt", Name: "apt", Bytes: 1e9, Frees: 1e9, Level: item.Safe,
			Action: item.Action{Kind: item.Command, Argv: []string{"sudo", "apt-get", "clean"}}}
		prot := item.Item{ID: "prot", Source: "test", Kind: "archives", Name: "Archives", Path: filepath.Join(home, "Library/Caches/b"),
			Bytes: 1e9, Frees: 1e9, Level: item.Protected, Action: item.Action{Kind: item.Manual, How: "Xcode"}}
		out := []item.Item{cmd, dd, sudo, prot}
		for i := range out {
			out[i].Seal()
		}
		return out
	}
	return mc
}

func (mc *machine) item(id string) item.Item {
	for _, it := range mc.items(mc.home) {
		if it.ID == id {
			return it
		}
	}
	panic(id)
}

func TestCommandRunsAndIsMeasured(t *testing.T) {
	mc := newMachine(t)
	o := mc.executor(Default).Do(context.Background(), Step{Items: []item.Item{mc.item("cmd")}})[0]
	if o.How != Freed || o.Freed != 1e9 || len(mc.ran) != 1 {
		t.Fatalf("outcome %+v ran %v", o, mc.ran)
	}
}

func TestDryRunNeverActs(t *testing.T) {
	mc := newMachine(t)
	ex := mc.executor(DryRun)
	for _, id := range []string{"cmd", "dd"} {
		o := ex.Do(context.Background(), Step{Items: []item.Item{mc.item(id)}})[0]
		if o.How != Dry {
			t.Fatalf("%s: %+v", id, o)
		}
	}
	if len(mc.ran) != 0 {
		t.Fatalf("dry run ran %v", mc.ran)
	}
	if _, err := os.Stat(mc.item("dd").Path); err != nil {
		t.Fatal("dry run moved a folder")
	}
}

func TestTamperedItemIsRefused(t *testing.T) {
	mc := newMachine(t)
	// A caller swaps the command of a safe item: the module's own copy wins.
	it := mc.item("cmd")
	it.Action.Argv = []string{"/bin/rm", "-rf", "/"}
	o := mc.executor(Default).Do(context.Background(), Step{Items: []item.Item{it}})[0]
	if o.How != Freed || len(mc.ran) != 1 || mc.ran[0][0] != "/bin/tool" {
		t.Fatalf("%+v ran %v", o, mc.ran)
	}
}

func TestSudoAndProtectedAreRefused(t *testing.T) {
	mc := newMachine(t)
	ex := mc.executor(Default)
	for _, id := range []string{"sudo", "prot"} {
		it := mc.item(id)
		it.Level = item.Safe // even if a caller tampers with the level
		if id == "prot" {
			it.Action = item.Action{Kind: item.Folder}
		}
		o := ex.Do(context.Background(), Step{Items: []item.Item{it}})[0]
		if o.How != Refused {
			t.Fatalf("%s: %+v", id, o)
		}
	}
	if len(mc.ran) != 0 || len(mc.trashed) != 0 {
		t.Fatalf("ran %v, trashed %v", mc.ran, mc.trashed)
	}
	if _, err := os.Stat(filepath.Join(mc.home, "Library/Caches/b")); err != nil {
		t.Fatal("protected folder touched")
	}
}

func TestChangedSinceScanIsRefused(t *testing.T) {
	mc := newMachine(t)
	it := mc.item("cmd")
	ex := mc.executor(Default)
	// The folder is replaced: same path, new identity in the fingerprint.
	mc.items = func(home string) []item.Item {
		x := it
		x.Evidence = []string{"other-inode"}
		x.Seal()
		return []item.Item{x}
	}
	if o := ex.Do(context.Background(), Step{Items: []item.Item{it}})[0]; o.How != Refused || !strings.Contains(o.Error, "changed") {
		t.Fatalf("%+v", o)
	}
	// And gone entirely.
	mc.items = func(string) []item.Item { return nil }
	if o := ex.Do(context.Background(), Step{Items: []item.Item{it}})[0]; o.How != Refused || !strings.Contains(o.Error, "no longer") {
		t.Fatalf("%+v", o)
	}
	if len(mc.ran) != 0 {
		t.Fatal("stale item ran")
	}
}

func TestGuard(t *testing.T) {
	home := t.TempDir()
	ex := &Executor{Home: home}
	deep := filepath.Join(home, "a", "b", "c")
	link := filepath.Join(home, "a", "b", "link")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(deep, link); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		deep:                         true,
		home:                         false,
		filepath.Join(home, "a"):     false, // too close to home
		filepath.Join(home, "a/b"):   false,
		link:                         false, // symlink
		"/tmp":                       false, // outside home
		"relative/path":              false,
		filepath.Join(home, "a/b/x"): false, // missing
	}
	for p, ok := range cases {
		if err := ex.guard(p); (err == nil) != ok {
			t.Errorf("guard(%s) = %v, want ok=%v", p, err, ok)
		}
	}
}

func TestSafeFolderIsDeletedReviewFolderIsTrashed(t *testing.T) {
	dd := "Library/Developer/Xcode/DerivedData/App-x"
	for _, c := range []struct {
		mode   Mode
		review bool
		want   How
	}{{Default, false, Deleted}, {Permanent, false, Deleted}, {Default, true, Trashed}, {Permanent, true, Deleted}} {
		mc := newMachine(t)
		items := mc.items
		mc.items = func(home string) []item.Item {
			out := items(home)
			if c.review {
				out[1].Level = item.Review
				out[1].Seal()
			}
			return out
		}
		o := mc.executor(c.mode).Do(context.Background(), Step{Items: []item.Item{mc.item("dd")}})[0]
		_, err := os.Stat(filepath.Join(mc.home, dd))
		if o.How != c.want || (c.want == Deleted) != os.IsNotExist(err) || (c.want == Trashed) != (len(mc.trashed) == 1) {
			t.Fatalf("%+v: %+v trashed %v", c, o, mc.trashed)
		}
	}
}

func TestFamilyBatchesSplitByWhatRemovalCosts(t *testing.T) {
	mk := func(tool, id, action string, l item.Level) item.Item {
		return item.Item{ID: tool + ":" + id, Source: tool, Level: l, Action: item.Action{Kind: item.Delegate},
			Delegate: &item.Delegation{Tool: tool, ID: id, Action: action}}
	}
	steps := Plan([]item.Item{mk("fell", "a", "retire", item.Safe), mk("fell", "b", "strip", item.Review), mk("nodekill", "c", "", item.Safe),
		mk("fell", "d", "retire", item.Review), mk("fell", "e", "strip", item.Safe), mk("nodekill", "f", "", item.Review)})
	got := ""
	for _, s := range steps {
		got += fmt.Sprintf("%s:%d:%d ", s.Tool, s.Class, len(s.Items))
	}
	if got != "fell:0:1 fell:1:1 fell:2:2 nodekill:0:1 nodekill:1:1 " {
		t.Fatal(got)
	}
	for _, c := range []struct {
		mode  Mode
		class Class
		want  family.Mode
	}{{Default, Rebuilds, family.Permanent}, {Default, Costly, family.Trash}, {Default, Retired, family.Trash},
		{Permanent, Costly, family.Permanent}, {Permanent, Retired, family.Trash}, {DryRun, Retired, family.DryRun}} {
		if m := c.mode.family(c.class); m != c.want {
			t.Errorf("%+v: %v", c, m)
		}
	}
}

func TestCancelledContextActsOnNothing(t *testing.T) {
	mc := newMachine(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if o := mc.executor(Default).Do(ctx, Step{Items: []item.Item{mc.item("cmd")}})[0]; o.How != Refused {
		t.Fatalf("%+v", o)
	}
	if len(mc.ran) != 0 {
		t.Fatal("ran after cancel")
	}
}

func TestPlanOrdersAndBatches(t *testing.T) {
	a := item.Item{ID: "a", Priority: 5, Action: item.Action{Kind: item.Command}}
	b := item.Item{ID: "b", Priority: -1, Action: item.Action{Kind: item.Command}}
	d1 := item.Item{ID: "d1", Action: item.Action{Kind: item.Delegate}, Delegate: &item.Delegation{Tool: "nodekill"}}
	d2 := item.Item{ID: "d2", Action: item.Action{Kind: item.Delegate}, Delegate: &item.Delegation{Tool: "nodekill"}}
	steps := Plan([]item.Item{a, d1, b, d2})
	if len(steps) != 3 || steps[0].Items[0].ID != "b" || steps[1].Items[0].ID != "a" || steps[2].Tool != "nodekill" || len(steps[2].Items) != 2 {
		t.Fatalf("%+v", steps)
	}
}

// fakeTool answers apply with a fixed result and records the plan.
func TestDelegateSendsOnlyIDsAndUserFlags(t *testing.T) {
	var gotArgs []string
	var gotPlan map[string]any
	fam := &family.Family{Home: "/h", Run: func(_ context.Context, stdin []byte, argv ...string) ([]byte, int, error) {
		gotArgs = argv
		_ = json.Unmarshal(stdin, &gotPlan)
		return []byte(`{"schema_version":1,"results":[{"id":"art-1","status":"done","estimated_bytes":500},{"id":"art-2","status":"refused","error":"changed since the scan"}]}`), 3, nil
	}}
	ex := &Executor{Mode: DryRun, Home: "/h", Family: fam, Free: func(string) int64 { return 0 },
		Tools: map[string]family.Tool{"nodekill": {Name: "nodekill", Path: "/bin/nodekill", Contract: true}}}
	mk := func(id string) item.Item {
		return item.Item{ID: "nodekill:" + id, Name: id, Source: "nodekill", Level: item.Review, Action: item.Action{Kind: item.Delegate},
			Delegate: &item.Delegation{Tool: "nodekill", ID: id, Fingerprint: "fp-" + id}}
	}
	outs := ex.Do(context.Background(), Step{Tool: "nodekill", Items: []item.Item{mk("art-1"), mk("art-2")}})
	if strings.Join(gotArgs, " ") != "/bin/nodekill apply --plan - --json --dry-run" {
		t.Fatalf("args %v", gotArgs)
	}
	if strings.Contains(strings.Join(gotArgs, " "), "--force") || strings.Contains(strings.Join(gotArgs, " "), "--unlock") {
		t.Fatal("never pass override flags")
	}
	entries := gotPlan["items"].([]any)
	first := entries[0].(map[string]any)
	if len(first) != 2 || first["id"] != "art-1" || first["fingerprint"] != "fp-art-1" {
		t.Fatalf("plan entry %v", first)
	}
	if outs[0].How != Delegated || outs[1].How != Refused || outs[1].Error == "" {
		t.Fatalf("%+v", outs)
	}
}

func TestDelegateWithoutContractIsRefused(t *testing.T) {
	ex := &Executor{Home: "/h", Free: func(string) int64 { return 0 }, Tools: map[string]family.Tool{"flutterkill": {Name: "flutterkill"}}}
	it := item.Item{ID: "x", Action: item.Action{Kind: item.Delegate}, Delegate: &item.Delegation{Tool: "flutterkill"}}
	if o := ex.Do(context.Background(), Step{Tool: "flutterkill", Items: []item.Item{it}})[0]; o.How != Refused {
		t.Fatalf("%+v", o)
	}
}

func TestDelegatedTrashIsMarked(t *testing.T) {
	var args []string
	fam := &family.Family{Home: "/h", Run: func(_ context.Context, _ []byte, argv ...string) ([]byte, int, error) {
		args = argv
		return []byte(`{"schema_version":1,"results":[{"id":"t","status":"done","action":"trash","estimated_bytes":5},{"id":"c","status":"done","action":"command","estimated_bytes":7}]}`), 0, nil
	}}
	mk := func(id string) item.Item {
		return item.Item{ID: "nodekill:" + id, Source: "nodekill", Level: item.Safe, Action: item.Action{Kind: item.Delegate},
			Delegate: &item.Delegation{Tool: "nodekill", ID: id}}
	}
	for _, c := range []struct {
		mode  Mode
		class Class
	}{{Default, Costly}, {Default, Rebuilds}, {Permanent, Costly}, {Permanent, Retired}} {
		ex := &Executor{Mode: c.mode, Home: "/h", Family: fam, Free: func(string) int64 { return 0 },
			Tools: map[string]family.Tool{"nodekill": {Name: "nodekill", Path: "/bin/nodekill", Contract: true}}}
		outs := ex.Do(context.Background(), Step{Tool: "nodekill", Items: []item.Item{mk("t"), mk("c")}, Class: c.class})
		inTrash := c.mode.toTrash(c.class)
		if outs[0].InTrash != inTrash || outs[1].InTrash || slices.Contains(args, "--permanent") == inTrash {
			t.Fatalf("%+v: %+v %v", c, outs, args)
		}
	}
}

func TestCommandErrorIsOneLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	err := RunCommand(context.Background(), nil, []string{"/bin/sh", "-c", "echo first; echo 'waiting for lock' >&2; echo 'error: Timeout' >&2; echo >&2; exit 2"})
	if err == nil || err.Error() != "sh: waiting for lock / error: Timeout" {
		t.Fatalf("%v", err)
	}
}

func TestLastLinesSplitsProgressAndCaps(t *testing.T) {
	if got := lastLines("Downloading 10%\rDownloading 90%\rError: disk full\n", 2); got != "Downloading 90% / Error: disk full" {
		t.Fatalf("%q", got)
	}
	if got := lastLines(strings.Repeat("x", 1000), 1); len([]rune(got)) != maxErrLine || !strings.HasSuffix(got, "…") {
		t.Fatalf("%d runes", len([]rune(got)))
	}
}

func TestCeilingThatFreesLittleIsNotClaimed(t *testing.T) {
	for _, upTo := range []bool{false, true} {
		mc := newMachine(t)
		items := mc.items
		mc.items = func(home string) []item.Item {
			out := items(home)
			out[0].UpTo = upTo
			return out
		}
		ex := mc.executor(Default)
		ex.Run = func(context.Context, []string, []string) error { return nil }
		o := ex.Do(context.Background(), Step{Items: []item.Item{mc.item("cmd")}})[0]
		if o.How != Freed || o.Claimed == upTo || o.UpTo != upTo || o.Counted() != map[bool]int64{false: 1e9, true: 0}[upTo] {
			t.Fatalf("upTo %v: %+v", upTo, o)
		}
	}
}

func TestCommandWhoseChildKeepsOutputOpenSucceeds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	start := time.Now()
	if err := RunCommand(context.Background(), nil, []string{"/bin/sh", "-c", "sleep 30 & echo done"}); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("waited for the child")
	}
}

func TestCeilingIsCountedInFullUntilMeasured(t *testing.T) {
	for _, how := range []How{Dry, Refused, Failed} {
		if o := (Outcome{How: how, Estimate: 1e9, Freed: -1, UpTo: true}); o.Counted() != 1e9 {
			t.Fatalf("%s: %d", how, o.Counted())
		}
	}
}
