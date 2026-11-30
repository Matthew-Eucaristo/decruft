package report

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/Matthew-Eucaristo/decruft/internal/act"
	"github.com/Matthew-Eucaristo/decruft/internal/disk"
	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/trash"
)

func scan(t *testing.T) Scan {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses POSIX home paths")
	}
	home := "/Users/someone"
	return Scan{Home: home, Version: "test",
		Disk:     disk.Info{Name: "Disk", Total: 100e9, Free: 20e9, Purgeable: 5e9, Swap: -1, Trash: -1, TrashNote: "the Trash cannot be read"},
		Warnings: []string{"fell: could not read " + home + "/dev/x"},
		Items: []item.Item{
			{ID: "a", Name: "Go build cache", Category: item.Go, Path: home + "/Library/Caches/go-build", Bytes: 2e9, Frees: 2e9, Level: item.Safe,
				Action: item.Action{Kind: item.Command, Argv: []string{home + "/go/bin/tool", "clean"}}},
			{ID: "b", Name: "Runtime", Category: item.Xcode, Bytes: 8e9, Frees: 8e9, Level: item.Review, SystemData: true,
				Action: item.Action{Kind: item.Command, Argv: []string{"/usr/bin/xcrun", "simctl", "runtime", "delete", "X"}}},
		}}
}

func TestJSONHasNoHomePath(t *testing.T) {
	var b bytes.Buffer
	s := scan(t)
	s.Items = append(s.Items, item.Item{ID: "c", Name: "Transcripts", Category: item.Agents, Level: item.Protected, Note: "in " + s.Home + "/.claude",
		Reasons:  []item.Reason{{Code: "x", Level: item.Protected, Detail: "see " + s.Home + "/.claude/settings.json"}},
		Action:   item.Action{Kind: item.Manual, How: "edit " + s.Home + "/.claude/settings.json", Argv: []string{"hf", "--cache-dir=" + s.Home + "/.cache"}},
		Delegate: &item.Delegation{Tool: "fell", Text: "retire " + s.Home + "/dev/wt"}})
	if err := JSON(&b, s); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	if strings.Contains(out, "/Users/someone") {
		t.Fatalf("home path leaked:\n%s", out)
	}
	for _, want := range []string{`"~/Library/Caches/go-build"`, `"~/go/bin/tool"`, `"schema_version": 1`, `"removable_bytes": 10000000000`} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in\n%s", want, out)
		}
	}
}

func TestListExplainsHiddenSpace(t *testing.T) {
	var b bytes.Buffer
	List(&b, scan(t))
	out := b.String()
	for _, want := range []string{"Purgeable 5.0 GB", "simulator runtimes 8.0 GB", "Trash cannot be read", "runs tool clean", "~/dev/x"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
	if strings.Contains(out, "/Users/someone") {
		t.Fatal("home path leaked")
	}
}

func TestReceiptKeepsKindsApart(t *testing.T) {
	r := Receipt{Before: 10e9, After: 13e9, Regrows: true, Outcomes: []act.Outcome{
		{Name: "a", How: act.Trashed, Estimate: 1e9},
		{Name: "b", How: act.Freed, Estimate: 3e9, What: "/opt/homebrew/bin/go clean -cache"},
		{Name: "c", How: act.Delegated, Source: "nodekill", Estimate: 2e9, InTrash: true},
		{Name: "f", How: act.Delegated, Source: "nodekill", Estimate: 5e8},
		{Name: "d", How: act.Refused, Estimate: 1e9, Error: "changed since the scan"},
		{Name: "e", How: act.Freed, Estimate: 4e9, What: "xcrun simctl runtime delete X", Claimed: true},
	}}
	text := strings.Join(r.Lines(), "\n")
	for _, want := range []string{"Moved to " + trash.Name, "1.0 GB", "Freed now", "go clean -cache", "Delegated", "nodekill ×2", "2.0 GB of it went to the " + trash.Name,
		"Refused", "changed since the scan", "Claimed, not freed", "10.0 GB → 13.0 GB", "+3.0 GB measured", "3.0 GB more when you empty"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "/opt/homebrew") {
		t.Fatal("commands are shown by name")
	}
}

func TestDryRunReceipt(t *testing.T) {
	r := Receipt{Before: 1, After: 1, Outcomes: []act.Outcome{{How: act.Dry, Estimate: 5e9}}}
	text := strings.Join(r.Lines(), "\n")
	if !strings.Contains(text, "Would free (dry run)") || strings.Contains(text, "Free space") {
		t.Fatal(text)
	}
}

func TestReceiptCountsACeilingAsMeasured(t *testing.T) {
	r := Receipt{Before: 10e9, After: 13e9, Outcomes: []act.Outcome{
		{Name: "go", How: act.Freed, Estimate: 3e9, Freed: 3e9, What: "go clean -cache"},
		{Name: "uv", How: act.Freed, Estimate: 1.4e9, Freed: 2e6, UpTo: true, What: "uv cache prune"},
	}}
	freed := func() int64 { _, _, f, _, _, _, _, _ := r.Buckets(); return f.Bytes }
	if got := freed(); got != 3e9+2e6 {
		t.Fatalf("freed %d", got)
	}
	r.Outcomes[1].Freed = 9e9
	if got := freed(); got != 3e9+1.4e9 {
		t.Fatalf("a ceiling is never exceeded: %d", got)
	}
}

func TestListSaysWhyUnderTheAction(t *testing.T) {
	s := scan(t)
	s.Items[1].Reasons = []item.Reason{{Code: "only_runtime", Level: item.Review, Detail: "the only iOS runtime"}}
	s.Items[1].Note = "last used in " + s.Home + "/dev/app"
	var b bytes.Buffer
	List(&b, s)
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		if !strings.Contains(l, "runs xcrun simctl") {
			continue
		}
		why := lines[i+1]
		if strings.TrimSpace(why) != "the only iOS runtime · last used in ~/dev/app" || strings.Index(why, "the only") != strings.Index(l, "runs xcrun") {
			t.Fatalf("why line not under the action:\n%s\n%s", l, why)
		}
		return
	}
	t.Fatalf("no runtime line:\n%s", b.String())
}
