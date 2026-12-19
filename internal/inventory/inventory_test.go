package inventory

import (
	"context"
	"testing"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/module"
)

func mkItem(source, id, path string, cat item.Category, kind item.Kind) item.Item {
	return item.Item{ID: id, Source: source, Category: cat, Kind: id, Path: path, Bytes: 10, Frees: 10, Level: item.Safe, Action: item.Action{Kind: kind}}
}

func ids(items []item.Item) map[string]bool {
	out := map[string]bool{}
	for _, it := range items {
		out[it.ID] = true
	}
	return out
}

func TestDedupe(t *testing.T) {
	dirtyWT := mkItem("worktrees", "dirty-wt", "/h/dev/app/.worktrees/dirty", item.Worktrees, item.Manual)
	dirtyWT.Level = item.Protected
	items := []item.Item{
		mkItem("worktrees", "wt", "/h/dev/app/.claude/worktrees/a", item.Worktrees, item.Retire),
		mkItem("node", "nm", "/h/dev/app/.claude/worktrees/a/node_modules", item.Node, item.Folder),
		dirtyWT,
		mkItem("node", "dirty-dist", "/h/dev/app/.worktrees/dirty/dist", item.Node, item.Folder),
		mkItem("agents", "history", "/h/.claude", item.Agents, item.None),
		mkItem("rust", "target", "/h/.claude/worktrees/x/target", item.Rust, item.Folder),
		mkItem("polyglot", "gradle-outer", "/h/.gradle/caches", item.Android, item.None),
		mkItem("android", "gradle-9", "/h/.gradle/caches/9.5.0", item.Android, item.Folder),
		mkItem("node", "tauri-target", "/h/dev/desk/src-tauri/target", item.Node, item.Folder),
		mkItem("rust", "cargo-target", "/h/dev/desk/src-tauri/target", item.Rust, item.Folder),
	}
	out, dropped := Dedupe(items)
	got := ids(out)
	want := []string{"wt", "dirty-wt", "history", "target", "gradle-9", "cargo-target"}
	for _, id := range want {
		if !got[id] {
			t.Errorf("missing %s", id)
		}
	}
	if len(out) != len(want) || dropped != len(items)-len(want) {
		t.Fatalf("kept %v (dropped %d)", got, dropped)
	}
}

func TestDedupeKeepsSameSourceSiblings(t *testing.T) {
	items := []item.Item{
		mkItem("xcode", "a", "/h/a", item.Xcode, item.Folder),
		mkItem("xcode", "b", "/h/a/b", item.Xcode, item.Folder),
	}
	if out, _ := Dedupe(items); len(out) != 2 {
		t.Fatal("one module's own items are never deduplicated against each other")
	}
}

func TestVisibleDropsEmpty(t *testing.T) {
	out := Visible([]item.Item{{ID: "a", Bytes: 0}, {ID: "b", Bytes: -1}, {ID: "c", Bytes: 5}})
	if len(out) != 2 || out[0].ID != "b" {
		t.Fatalf("%+v", out)
	}
}

func TestCollectSurvivesAPanickingModule(t *testing.T) {
	bad := module.Module{ID: "bad", Name: "Bad", Scan: func(context.Context, *module.Env) module.Result { panic("boom") }}
	good := module.Module{ID: "good", Independent: true, Scan: func(context.Context, *module.Env) module.Result {
		return module.Result{Items: []item.Item{{ID: "g", Bytes: 1, Level: item.Safe}}}
	}}
	s := &Scanner{Env: &module.Env{}, Modules: []module.Module{bad, good}}
	sources, items, warns, _ := s.Collect(context.Background())
	if sources[0].Status != Failed || sources[0].Error == "" || sources[1].Status != Done {
		t.Fatalf("unexpected scan status: %+v", sources)
	}
	if len(items) != 1 || len(warns) != 1 || items[0].Fingerprint == "" {
		t.Fatalf("items %+v warns %v", items, warns)
	}
}
