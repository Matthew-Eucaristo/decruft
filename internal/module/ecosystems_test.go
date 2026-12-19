package module

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func TestNodeSmartUsageDifferentiation(t *testing.T) {
	home := t.TempDir()
	root := mkdir(t, home, "dev")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	oldProj := mkdir(t, root, "old-web")
	mustWriteFile(t, filepath.Join(oldProj, "package.json"), `{"name":"old-web","dependencies":{"next":"15.0.0"}}`)
	mustWriteFile(t, filepath.Join(oldProj, "pnpm-lock.yaml"), "lockfileVersion: 9\n")
	mkdir(t, oldProj, "node_modules", "next")
	mustWriteFile(t, filepath.Join(oldProj, "node_modules", "next", "index.js"), "x")
	mkdir(t, oldProj, ".next", "cache")
	mustWriteFile(t, filepath.Join(oldProj, ".next", "cache", "a"), "x")

	oldTime := now.Add(-30 * 24 * time.Hour)
	for _, f := range []string{
		filepath.Join(oldProj, "package.json"),
		filepath.Join(oldProj, "pnpm-lock.yaml"),
		filepath.Join(oldProj, "node_modules", "next", "index.js"),
	} {
		_ = os.Chtimes(f, oldTime, oldTime)
	}

	// Live project with active dev server → Live!
	liveProj := mkdir(t, root, "live-web")
	mustWriteFile(t, filepath.Join(liveProj, "package.json"), `{"name":"live-web","dependencies":{"next":"15.0.0"}}`)
	mustWriteFile(t, filepath.Join(liveProj, "package-lock.json"), "{}")
	mkdir(t, liveProj, "node_modules", "next")
	mustWriteFile(t, filepath.Join(liveProj, "node_modules", "next", "index.js"), "x")

	// Remotion project out/ → Protected!
	vid := mkdir(t, root, "promo-video")
	mustWriteFile(t, filepath.Join(vid, "package.json"), `{"name":"promo-video","dependencies":{"remotion":"4.0.0"}}`)
	mkdir(t, vid, "out")
	mustWriteFile(t, filepath.Join(vid, "out", "final.mp4"), "video")

	idx := workspace.Scan(context.Background(), home, []string{root}, "")
	env := fakeEnv(t, nil)
	env.Home = home
	env.Workspace = idx
	env.Now = func() time.Time { return now }
	env.Procs = &procs.Table{
		SelfPID:  999,
		CwdKnown: true,
		Procs:    []procs.Proc{{PID: 101, Command: "node", Args: "next dev", Cwd: liveProj}},
	}

	res := Node().Scan(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range res.Items {
		byName[it.Name] = it
	}

	if got := byName["old-web · node_modules"]; got.Level != item.Review {
		t.Fatalf("old-web node_modules: want review, got %+v", got)
	}
	if got := byName["old-web · .next"]; got.Level != item.Review {
		t.Fatalf("old-web .next: want review, got %+v", got)
	}
	if got := byName["live-web · node_modules"]; got.Level != item.Live {
		t.Fatalf("live-web node_modules: want live, got %+v", got)
	}
	if got := byName["promo-video · out"]; got.Level != item.Protected {
		t.Fatalf("remotion out: want protected, got %+v", got)
	}
}

func TestRustAndPythonSmartDetection(t *testing.T) {
	home := t.TempDir()
	root := mkdir(t, home, "dev")
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

	rs := mkdir(t, root, "crate-a")
	mustWriteFile(t, filepath.Join(rs, "Cargo.toml"), "[package]\nname=\"a\"\n")
	mkdir(t, rs, "target")
	mustWriteFile(t, filepath.Join(rs, "target", "CACHEDIR.TAG"), "Signature: 8a477f597d28d172789f06886806bc55\n")
	oldTime := now.Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(filepath.Join(rs, "Cargo.toml"), oldTime, oldTime)

	py := mkdir(t, root, "ml-app")
	mustWriteFile(t, filepath.Join(py, "pyproject.toml"), "[project]\nname=\"ml\"\n")
	mustWriteFile(t, filepath.Join(py, "uv.lock"), "")
	mkdir(t, py, ".venv")
	mustWriteFile(t, filepath.Join(py, ".venv", "pyvenv.cfg"), "home = /usr/bin\n")
	mkdir(t, py, ".pytest_cache")
	mustWriteFile(t, filepath.Join(py, ".pytest_cache", "v"), "1")
	_ = os.Chtimes(filepath.Join(py, "pyproject.toml"), oldTime, oldTime)
	_ = os.Chtimes(filepath.Join(py, "uv.lock"), oldTime, oldTime)

	idx := workspace.Scan(context.Background(), home, []string{root}, "")
	env := fakeEnv(t, nil)
	env.Home = home
	env.Workspace = idx
	env.Now = func() time.Time { return now }
	env.Procs = &procs.Table{SelfPID: 999}

	rsRes := Rust().Scan(context.Background(), env)
	if len(rsRes.Items) != 1 || rsRes.Items[0].Level != item.Review {
		t.Fatalf("rust target: %+v", rsRes.Items)
	}

	pyRes := Python().Scan(context.Background(), env)
	foundVenv, foundPytest := false, false
	for _, it := range pyRes.Items {
		if it.Kind == "python-venv" && it.Level == item.Review {
			foundVenv = true
		}
		if it.Kind == "pytest-cache" && it.Level == item.Review {
			foundPytest = true
		}
	}
	if !foundVenv || !foundPytest {
		t.Fatalf("python items missing review venv or pytest: %+v", pyRes.Items)
	}
}

func TestPolyglotBrowserAndJetBrainsSmartDetection(t *testing.T) {
	home := t.TempDir()
	mkdir(t, home, "Library", "Caches", "ms-playwright", "chromium-1140")
	mkdir(t, home, "Library", "Caches", "JetBrains", "GoLand2025.2")
	mkdir(t, home, "Library", "Caches", "JetBrains", "GoLand2026.1")

	env := fakeEnv(t, nil)
	env.Home = home
	env.OS = "darwin"
	env.Workspace = &workspace.Index{}
	env.Procs = &procs.Table{SelfPID: 999}

	res := Polyglot().Scan(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range res.Items {
		byName[it.Name] = it
	}
	if got := byName["Playwright browser binaries"]; got.Level != item.Review {
		t.Fatalf("unreferenced Playwright should require review: %+v", got)
	}
	if got := byName["JetBrains cache · GoLand2025.2"]; got.Level != item.Review {
		t.Fatalf("superseded JetBrains cache should require review: %+v", got)
	}
	if got := byName["JetBrains cache · GoLand2026.1"]; got.Level != item.Review {
		t.Fatalf("current JetBrains cache should be review: %+v", got)
	}

	// Now with a project using Playwright -> becomes Review naming the project!
	env.Workspace.UsesPlaywright = []string{"e2e-suite"}
	res2 := Polyglot().Scan(context.Background(), env)
	for _, it := range res2.Items {
		if it.Kind == "playwright-browsers" && it.Level != item.Review {
			t.Fatalf("referenced Playwright should be review: %+v", it)
		}
	}
}

func TestWindowsPlatformModule(t *testing.T) {
	home := t.TempDir()
	local := mkdir(t, home, "AppData", "Local")
	mkdir(t, home, "scoop", "cache")
	mkdir(t, local, "Temp", "WinGet")
	mkdir(t, local, "CrashDumps")
	wslDir := mkdir(t, local, "Packages", "CanonicalGroupLimited.Ubuntu_79rhkp1fndgsc", "LocalState")
	mustWriteFile(t, filepath.Join(wslDir, "ext4.vhdx"), "disk")

	env := fakeEnv(t, nil)
	env.Home = home
	env.OS = "windows"
	env.Getenv = func(k string) string {
		if k == "LOCALAPPDATA" {
			return local
		}
		return ""
	}
	env.Procs = &procs.Table{SelfPID: 999}

	res := Windows().Scan(context.Background(), env)
	byKind := map[string]item.Item{}
	for _, it := range res.Items {
		byKind[it.Kind] = it
	}
	if d := byKind["windows-crashdumps"]; d.Level != item.Protected || d.Action.Kind != item.None {
		t.Fatalf("crash dumps must be read-only: %+v", d)
	}
	if byKind["scoop-cache"].Level != item.Review {
		t.Fatalf("scoop cache: %+v", byKind["scoop-cache"])
	}
	if byKind["winget-cache"].Level != item.Review {
		t.Fatalf("winget cache: %+v", byKind["winget-cache"])
	}
	if byKind["wsl-vhdx"].Level != item.Protected || byKind["wsl-vhdx"].Category != item.Containers {
		t.Fatalf("wsl vhdx: %+v", byKind["wsl-vhdx"])
	}
}

func mustWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFlutterBuildChangesAfterExport(t *testing.T) {
	env := fakeEnv(t, nil)
	project := mkdir(t, env.Home, "dev", "app")
	if out, err := exec.Command("git", "-C", project, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	build := mkdir(t, project, "build")
	mustWriteFile(t, filepath.Join(project, "pubspec.yaml"), "name: app")
	ctx := context.Background()
	env.Workspace = workspace.Scan(ctx, env.Home, []string{project}, "")
	items := scanFlutter(ctx, env).Items
	if len(items) != 1 || items[0].Level != item.Review || items[0].Auto() || items[0].Has("release_output") {
		t.Fatal(items)
	}
	items[0].Seal()
	env.CheckPath = build
	mkdir(t, build, "ios", "archive", "Example.xcarchive")
	fresh := scanFlutter(ctx, env).Items[0]
	fresh.Seal()
	if fresh.Auto() || !fresh.Has("release_output") || fresh.Fingerprint == items[0].Fingerprint {
		t.Fatal(fresh)
	}
}

func TestWebpackCacheAfterSwitchToVite(t *testing.T) {
	env := fakeEnv(t, nil)
	root := mkdir(t, env.Home, "dev", "video")
	if out, err := exec.Command("git", "-C", root, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	mustWriteFile(t, filepath.Join(root, "package.json"), `{"dependencies":{"vite":"7.0.0"}}`)
	cache := mkdir(t, root, "node_modules", ".cache", "webpack")
	mustWriteFile(t, filepath.Join(root, "node_modules", "patched.js"), "edited")
	pack := filepath.Join(cache, "index.pack")
	mustWriteFile(t, pack, "wpc\x01payload")
	ctx := context.Background()
	env.Workspace = workspace.Scan(ctx, env.Home, []string{root}, "")
	env.Measure = measure
	items := Node().Scan(ctx, env).Items
	if len(items) != 2 || items[0].Path != cache || items[0].Level != item.Review || items[0].Auto() || items[1].Selectable() {
		t.Fatal(items)
	}
	if items[0].Bytes+items[1].Bytes != measure(filepath.Join(root, "node_modules")).Bytes {
		t.Fatal(items)
	}
	env.CheckPath = cache
	mustWriteFile(t, pack, "user data")
	if it := Node().Scan(ctx, env).Items[0]; it.Selectable() || !it.Has("unexpected_content") {
		t.Fatal(it)
	}
	mustWriteFile(t, pack, "wpc\x01payload")
	if out, err := exec.Command("git", "-C", root, "add", "-f", "node_modules/.cache/webpack/index.pack").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if it := Node().Scan(ctx, env).Items[0]; it.Selectable() || !it.Has("git_tracked") {
		t.Fatal(it)
	}
}
