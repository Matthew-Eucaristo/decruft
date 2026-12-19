package act

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/module"
)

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
		it.Level = item.Safe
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
	mc.items = func(home string) []item.Item {
		x := it
		x.Evidence = []string{"other-inode"}
		x.Seal()
		return []item.Item{x}
	}
	if o := ex.Do(context.Background(), Step{Items: []item.Item{it}})[0]; o.How != Refused || !strings.Contains(o.Error, "changed") {
		t.Fatalf("%+v", o)
	}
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
	xdg := filepath.Join(home, ".cache", "zig")
	m2 := filepath.Join(home, ".m2", "repository")
	ard := filepath.Join(home, ".arduino15", "staging")
	sshSub := filepath.Join(home, ".ssh", "keys")
	link := filepath.Join(home, "a", "b", "link")
	for _, d := range []string{deep, xdg, m2, ard, sshSub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(deep, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(deep, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	cases := map[string]bool{
		filepath.Join(link, "child"):  false,
		deep:                          true,
		xdg:                           true,
		m2:                            true,
		ard:                           true,
		filepath.Join(home, ".cache"): false,
		sshSub:                        false,
		home:                          false,
		filepath.Join(home, "a"):      false,
		filepath.Join(home, "a/b"):    false,
		link:                          false,
		"/tmp":                        false,
		"relative/path":               false,
		filepath.Join(home, "a/b/x"):  false,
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

func TestPlanOrdersByPriority(t *testing.T) {
	a := item.Item{ID: "a", Priority: 5, Action: item.Action{Kind: item.Command}}
	b := item.Item{ID: "b", Priority: -1, Action: item.Action{Kind: item.Command}}
	steps := Plan([]item.Item{a, b})
	if len(steps) != 2 || steps[0].Items[0].ID != "b" || steps[1].Items[0].ID != "a" {
		t.Fatalf("%+v", steps)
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

func TestFailedCommandReportsPartialFree(t *testing.T) {
	mc := newMachine(t)
	ex := mc.executor(Default)
	ex.Run = func(context.Context, []string, []string) error {
		mc.free += 250e6
		return fmt.Errorf("go: unlinkat dir: directory not empty")
	}
	o := ex.Do(context.Background(), Step{Items: []item.Item{mc.item("cmd")}})[0]
	if o.How != Failed || o.Freed != 250e6 || !strings.Contains(o.Error, "freed 250.0 MB before failing") {
		t.Fatalf("unexpected outcome: %+v", o)
	}
}

func TestRetireAlwaysTrashesEvenInPermanentMode(t *testing.T) {
	mc := newMachine(t)
	wt := filepath.Join(mc.home, "dev", "repo-wt", "feat")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	base := mc.items
	mc.items = func(home string) []item.Item {
		out := base(home)
		ret := item.Item{
			ID: "wt", Source: "test", Kind: "git-worktree", Name: "repo · feat", Path: wt,
			Bytes: 1e9, Frees: 1e9, Level: item.Review,
			Action: item.Action{Kind: item.Retire, Retire: &item.RetireSpec{MainRepo: filepath.Join(home, "dev", "repo"), HeadSHA: "abc123"}},
		}
		ret.Seal()
		return append(out, ret)
	}
	o := mc.executor(Permanent).Do(context.Background(), Step{Items: []item.Item{mc.item("wt")}})[0]
	if o.How != Trashed || len(mc.trashed) != 1 || mc.trashed[0] != wt {
		t.Fatalf("retire outcome=%+v trashed=%v", o, mc.trashed)
	}
}

func TestRescueFailureKeepsWorktree(t *testing.T) {
	mc := newMachine(t)
	ex := mc.executor(Default)
	it := item.Item{Path: t.TempDir(), Action: item.Action{Kind: item.Retire, Retire: &item.RetireSpec{MainRepo: mc.home}}}
	for _, failure := range []string{"create", "verify"} {
		calls := 0
		ex.Run = func(_ context.Context, _ []string, argv []string) error {
			calls++
			if argv[3] != "bundle" {
				t.Fatal(argv)
			}
			if argv[4] == failure {
				return fmt.Errorf("failed %s", failure)
			}
			return nil
		}
		if err := ex.retireWorktree(context.Background(), it); err == nil || calls == 0 || len(mc.trashed) > 0 {
			t.Fatalf("%s: %v, calls %d, trashed %v", failure, err, calls, mc.trashed)
		}
	}
	if err := os.WriteFile(filepath.Join(it.Path, ".decruft-rescue.bundle"), []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	ex.Run = func(context.Context, []string, []string) error { t.Fatal("overwriting bundle"); return nil }
	if err := ex.retireWorktree(context.Background(), it); err == nil {
		t.Fatal("expected existing bundle refusal")
	}
}
