package module

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

const devices = `{"devices":{
 "com.apple.CoreSimulator.SimRuntime.iOS-18-0":[{"udid":"OLD","name":"Old","state":"Shutdown","isAvailable":false,"dataPath":"/x/OLD/data","dataPathSize":100}],
 "com.apple.CoreSimulator.SimRuntime.iOS-27-0":[{"udid":"A","name":"iPhone","state":"Shutdown","isAvailable":true,"dataPath":"/x/A/data","dataPathSize":200},
                                                {"udid":"B","name":"iPad","state":"Booted","isAvailable":true,"dataPath":"/x/B/data","dataPathSize":300}]}}`

const runtimes = `{"R1":{"identifier":"R1","runtimeIdentifier":"com.apple.CoreSimulator.SimRuntime.iOS-27-0","platformIdentifier":"com.apple.platform.iphonesimulator","version":"27.0","build":"24A","deletable":true,"sizeBytes":8000000000,"state":"Ready"},
 "R2":{"identifier":"R2","runtimeIdentifier":"com.apple.CoreSimulator.SimRuntime.watchOS-11-0","platformIdentifier":"com.apple.platform.watchsimulator","version":"11.0","build":"22R","deletable":false,"sizeBytes":3000000000,"state":"Ready"}}`

func TestSimulators(t *testing.T) {
	env := fakeEnv(t, map[string]string{
		"xcrun --find simctl":          "/usr/bin/simctl",
		"xcrun simctl list devices -j": devices,
		"xcrun simctl runtime list -j": runtimes,
	})
	r := scanXcode(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range r.Items {
		byName[it.Name] = it
	}
	if u := byName["Unavailable simulators (1)"]; u.Level != item.Review || strings.Join(u.Action.Argv, " ") != "/bin/xcrun simctl delete unavailable" || u.Bytes != 100 {
		t.Fatalf("%+v", u)
	}
	if d := byName["Simulator · iPhone (iOS 27.0)"]; d.Level != item.Review || d.Action.Argv[3] != "A" {
		t.Fatalf("%+v", d)
	}
	if d := byName["Simulator · iPad (iOS 27.0)"]; d.Level != item.Live {
		t.Fatalf("a booted simulator is live: %+v", d)
	}
	rt := byName["iOS 27.0 simulator runtime"]
	if rt.Level != item.Live || !rt.SystemData || !rt.Has("only_runtime") {
		t.Fatalf("runtime with a booted device is live and the only iOS runtime: %+v", rt)
	}
	if w := byName["watchOS 11.0 simulator runtime"]; w.Selectable() || w.Action.Kind != item.Manual {
		t.Fatalf("not deletable: %+v", w)
	}
}

func TestDerivedDataIsLiveWhileXcodeRuns(t *testing.T) {
	env := fakeEnv(t, nil)
	mkdir(t, env.Home, "Library", "Developer", "Xcode", "DerivedData", "Shop-abcdefghijklmnopqrstuvwxyz")
	r := scanXcode(context.Background(), env)
	if len(r.Items) != 1 || r.Items[0].Name != "DerivedData · Shop" || r.Items[0].Level != item.Review || r.Items[0].Action.Kind != item.Folder {
		t.Fatalf("%+v", r.Items)
	}
	env.Running = func(n string) bool { return n == "Xcode" }
	if it := scanXcode(context.Background(), env).Items[0]; it.Level != item.Live {
		t.Fatalf("%+v", it)
	}
}

func TestDerivedDataNamesItsProject(t *testing.T) {
	env := fakeEnv(t, nil)
	dd := filepath.Join(env.Home, "Library", "Developer", "Xcode", "DerivedData")
	plist := func(dir, ws string) {
		p := mkdir(t, dd, dir)
		body := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>LastAccessedDate</key><date>2026-11-28T20:59:37Z</date><key>WorkspacePath</key><string>` + ws + `</string></dict></plist>`
		if err := os.WriteFile(filepath.Join(p, "info.plist"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shop := mkdir(t, env.Home, "dev", "shop", "ios", "Runner.xcworkspace")
	plist("Runner-abcdefghijklmnopqrstuvwxyz", shop)
	plist("Runner-zyxwvutsrqponmlkjihgfedcba", filepath.Join(env.Home, "dev", "gone", "ios", "Runner.xcworkspace"))
	plist("Shop-abcdefghijklmnopqrstuvwxyz", filepath.Join(env.Home, "dev", "shop", "Shop.xcodeproj"))
	mkdir(t, dd, "SDKExplicitPrecompiledModules", "x")
	byName := map[string]item.Item{}
	for _, it := range scanXcode(context.Background(), env).Items {
		byName[it.Name] = it
	}
	opened := time.Date(2026, 11, 28, 20, 59, 37, 0, time.UTC).Local().Format("2006-01-02")
	if it, ok := byName["DerivedData · Runner (shop/ios)"]; !ok || it.Note != "last opened "+opened {
		t.Fatalf("%+v", byName)
	}
	if it := byName["DerivedData · Runner (gone/ios)"]; !strings.Contains(it.Note, "~/dev/gone/ios/Runner.xcworkspace no longer exists") {
		t.Fatalf("%+v", it)
	}
	if _, ok := byName["DerivedData · Shop"]; !ok {
		t.Fatalf("a unique name stays short: %+v", byName)
	}
	if it := byName["DerivedData · SDK explicit modules"]; !it.Regrows {
		t.Fatalf("shared caches regrow: %+v", byName)
	}
}

func TestProjectGoneOnlyWhenCertain(t *testing.T) {
	home := t.TempDir()
	if !projectGone(filepath.Join(home, "dev", "gone", "Runner.xcworkspace"), home) {
		t.Fatal("a deleted project under home is gone")
	}
	for _, ws := range []string{"/Volumes/External/app/Runner.xcworkspace", filepath.Join(home, "Documents", "gone", "Runner.xcworkspace"), home} {
		if projectGone(ws, home) {
			t.Fatalf("%s reported gone", ws)
		}
	}
}

func TestDerivedDataProtectsPackageCheckouts(t *testing.T) {
	env := fakeEnv(t, nil)
	mkdir(t, env.Home, "Library", "Developer", "Xcode", "DerivedData", "Example-abcdefghijklmnopqrstuvwxyz", "SourcePackages", "checkouts")
	items := scanXcode(context.Background(), env).Items
	if len(items) != 1 || items[0].Selectable() || !items[0].Has("package_checkouts") {
		t.Fatal(items)
	}
}

func TestSwiftBuildProtectsCheckouts(t *testing.T) {
	env := fakeEnv(t, nil)
	root := mkdir(t, env.Home, "dev", "example")
	mkdir(t, root, ".build", "checkouts")
	mustWriteFile(t, filepath.Join(root, "Package.swift"), "import PackageDescription")
	ctx := context.Background()
	env.Workspace = workspace.Scan(ctx, env.Home, []string{root}, "")
	items := scanXcode(ctx, env).Items
	if len(items) != 1 || items[0].Selectable() || !items[0].Has("package_checkouts") {
		t.Fatal(items)
	}
}

func TestSharedCacheRechecksContents(t *testing.T) {
	env := fakeEnv(t, nil)
	dir := mkdir(t, env.Home, "Library", "Developer", "Xcode", "DerivedData", "ModuleCache.noindex")
	mustWriteFile(t, filepath.Join(dir, "Foundation.pcm"), "compiled")
	before := scanXcode(context.Background(), env).Items[0]
	before.Seal()
	if !before.Auto() {
		t.Fatal(before)
	}
	env.CheckPath = dir
	mustWriteFile(t, filepath.Join(dir, "release.ipa"), "export")
	after := scanXcode(context.Background(), env).Items[0]
	after.Seal()
	if after.Auto() || !after.Has("unexpected_content") || before.Fingerprint == after.Fingerprint {
		t.Fatal(after)
	}
}

func TestSimulatorPathProtection(t *testing.T) {
	env := fakeEnv(t, nil)
	env.Measure = func(string) Measured { return Measured{Bytes: 9, Unreadable: true} }
	d := simDevice{State: "Shutdown", UDID: "test", DataPath: "/x/test/data"}
	if it := simItem(env, "xcrun", "runtime", d); it.Selectable() || !it.Has("incomplete_scan") {
		t.Fatal(it)
	}
	d.DataPath = ""
	if it := simItem(env, "xcrun", "runtime", d); it.Selectable() || !it.Has("missing_device") {
		t.Fatal(it)
	}
}

func TestProjectModulesKeepSymbolsAndRejectChanges(t *testing.T) {
	env := fakeEnv(t, nil)
	dir := mkdir(t, env.Home, "Library", "Developer", "Xcode", "DerivedData", "Runner-abcdefghijklmnopqrstuvwxyz")
	cache := mkdir(t, dir, "Build", "Intermediates.noindex", "ArchiveIntermediates", "Runner", "IntermediateBuildFilesPath", "ExplicitPrecompiledModules")
	mustWriteFile(t, filepath.Join(dir, "info.plist"), "<plist><dict><key>WorkspacePath</key><string>/tmp/Runner.xcworkspace</string></dict></plist>")
	mustWriteFile(t, filepath.Join(dir, "symbols.dSYM"), "keep")
	mustWriteFile(t, filepath.Join(cache, "modules.timestamp"), "")
	for _, ext := range []string{"pcm", "dia", "d", "scan"} {
		mustWriteFile(t, filepath.Join(cache, "Foundation-0123456789."+ext), "generated")
	}
	env.Measure = measure
	items := scanXcode(context.Background(), env).Items
	if len(items) != 2 || items[0].Path != cache || items[0].Level != item.Review || items[0].Auto() || items[1].Selectable() {
		t.Fatal(items)
	}
	total := measure(dir)
	if items[0].Bytes+items[1].Bytes != total.Bytes || items[0].Frees+items[1].Frees != total.Frees {
		t.Fatal(items)
	}
	env.CheckPath = cache
	mustWriteFile(t, filepath.Join(cache, "app.ipa"), "export")
	if got := scanXcode(context.Background(), env).Items[0]; got.Selectable() || !got.Has("unexpected_content") {
		t.Fatal(got)
	}
	env.Running = func(name string) bool { return name == "xcodebuild" }
	if got := scanXcode(context.Background(), env).Items; len(got) != 1 || got[0].Level != item.Live {
		t.Fatal(got)
	}
}
