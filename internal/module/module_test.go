package module

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

// fakeEnv answers commands from a table and finds tools named in it.
func fakeEnv(t *testing.T, answers map[string]string) *Env {
	home := t.TempDir()
	return &Env{
		Home: home, OS: "darwin", Getenv: func(string) string { return "" },
		LookPath: func(name string) (string, error) {
			for k := range answers {
				if strings.HasPrefix(k, name+" ") || k == name {
					return "/bin/" + name, nil
				}
			}
			return "", errors.New("not found")
		},
		Output: func(_ context.Context, _ []string, argv ...string) ([]byte, error) {
			key := strings.TrimPrefix(strings.Join(argv, " "), "/bin/")
			if out, ok := answers[key]; ok {
				return []byte(out), nil
			}
			return nil, errors.New("no answer for " + key)
		},
		Running: func(string) bool { return false },
		Measure: func(p string) Measured {
			if _, err := os.Lstat(p); err != nil {
				return Measured{Missing: true}
			}
			return Measured{Bytes: 4096, Frees: 4096}
		},
	}
}

func mkdir(t *testing.T, parts ...string) string {
	p := filepath.Join(parts...)
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestParseSize(t *testing.T) {
	cases := map[string]int64{"373.3MB": 373_300_000, "1.2GB (50%)": 1_200_000_000, "0B": 0, "4.0 KiB": 4096, "1,024kB": 1_024_000, "12G": 12e9, "nope": -1, "5 parsecs": -1}
	for in, want := range cases {
		if got := parseSize(in); got != want {
			t.Errorf("parseSize(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestGoUsesGoEnvAndGoClean(t *testing.T) {
	env := fakeEnv(t, nil)
	cache, mod := mkdir(t, env.Home, "gocache"), mkdir(t, env.Home, "go", "pkg", "mod")
	mkdir(t, cache, "f0")
	env.LookPath = func(n string) (string, error) {
		if n == "go" {
			return "/bin/go", nil
		}
		return "", errors.New("no")
	}
	env.Output = func(_ context.Context, _ []string, argv ...string) ([]byte, error) {
		return json.Marshal(map[string]string{"GOCACHE": cache, "GOMODCACHE": mod})
	}
	r := scanGo(context.Background(), env)
	if len(r.Items) != 2 {
		t.Fatalf("%+v", r)
	}
	if got := strings.Join(r.Items[0].Action.Argv, " "); got != "/bin/go clean -cache" || !r.Items[0].Regrows {
		t.Fatalf("%s", got)
	}
	if got := strings.Join(r.Items[1].Action.Argv, " "); got != "/bin/go clean -modcache" {
		t.Fatalf("%s", got)
	}
}

func TestGoNotInstalledOffersNothing(t *testing.T) {
	if r := scanGo(context.Background(), fakeEnv(t, nil)); len(r.Items)+len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestHomebrew(t *testing.T) {
	env := fakeEnv(t, map[string]string{
		"brew autoremove -n":          "==> Would autoremove 2 unneeded formulae:\nicu4c@76\npython@3.12\n",
		"brew cleanup --prune=all -n": "Would remove: /x/a (1 file, 2MB)\nWould remove: /x/b (3 files, 371MB)\n==> This operation would free approximately 373.3MB of disk space.\n",
	})
	cellar := mkdir(t, env.Home, "Cellar")
	mkdir(t, cellar, "icu4c@76")
	mkdir(t, cellar, "python@3.12")
	inner := env.Output
	env.Output = func(ctx context.Context, e []string, argv ...string) ([]byte, error) {
		if len(argv) > 1 && argv[1] == "cleanup" && !slices.Contains(e, "HOMEBREW_NO_AUTOREMOVE=1") {
			t.Fatal("cleanup preview includes autoremove")
		}
		if strings.HasSuffix(strings.Join(argv, " "), "--cellar") {
			return []byte(cellar + "\n"), nil
		}
		return inner(ctx, e, argv...)
	}
	r := scanHomebrew(context.Background(), env)
	if len(r.Items) != 2 {
		t.Fatalf("%+v", r)
	}
	auto, clean := r.Items[0], r.Items[1]
	env.CheckKind = "brew-cleanup"
	checked := scanHomebrew(context.Background(), env)
	if len(checked.Items) != 1 || !slices.Contains(clean.Action.Env, "HOMEBREW_NO_AUTOREMOVE=1") || !slices.Equal(clean.Action.Env, checked.Items[0].Action.Env) {
		t.Fatal("cleanup could uninstall dependencies")
	}
	if auto.Level != item.Review || auto.Bytes != 8192 || auto.Priority >= clean.Priority || !strings.Contains(auto.Explain, "python@3.12") {
		t.Fatalf("autoremove %+v", auto)
	}
	if clean.Bytes != 373_300_000 || clean.Level != item.Review || clean.Auto() || !clean.Has("removes_logs") || strings.Join(clean.Action.Argv, " ") != "/bin/brew cleanup --prune=all" {
		t.Fatalf("cleanup %+v", clean)
	}
}

// brewWith is a Homebrew whose autoremove would take these formulae; each
// one maps to the commands its keg has, and those marked with a leading "+"
// are linked into PATH.
func brewWith(t *testing.T, kegs map[string][]string) *Env {
	t.Helper()
	var names []string
	for n := range kegs {
		names = append(names, n)
	}
	slices.Sort(names)
	env := fakeEnv(t, map[string]string{
		"brew autoremove -n":          "==> Would autoremove " + fmt.Sprint(len(names)) + " unneeded formulae:\n" + strings.Join(names, "\n") + "\n",
		"brew cleanup --prune=all -n": "",
	})
	cellar := mkdir(t, env.Home, "Cellar")
	prefixBin := mkdir(t, env.Home, "bin")
	onPath := map[string]string{}
	for n, cmds := range kegs {
		bin := mkdir(t, cellar, n, "1.0", "bin")
		for _, c := range cmds {
			linked := strings.HasPrefix(c, "+")
			c = strings.TrimPrefix(c, "+")
			exe := filepath.Join(bin, c)
			if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if linked {
				link := filepath.Join(prefixBin, c)
				if err := os.Symlink(exe, link); err != nil {
					t.Skip("no symlinks:", err)
				}
				onPath[c] = link
			}
		}
	}
	look := env.LookPath
	env.LookPath = func(name string) (string, error) {
		if p, ok := onPath[name]; ok {
			return p, nil
		}
		return look(name)
	}
	inner := env.Output
	env.Output = func(ctx context.Context, e []string, argv ...string) ([]byte, error) {
		if strings.HasSuffix(strings.Join(argv, " "), "--cellar") {
			return []byte(testfixReal(t, cellar) + "\n"), nil
		}
		return inner(ctx, e, argv...)
	}
	return env
}

// testfixReal resolves symlinks in a temp path (macOS /var → /private/var),
// as EvalSymlinks does for the linked commands.
func testfixReal(t *testing.T, p string) string {
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestHomebrewAutoremoveKeepsCommandsOnPath(t *testing.T) {
	// bun came in as a dependency, but its command is the one PATH runs.
	env := brewWith(t, map[string][]string{"bun": {"+bun", "+bunx"}, "icu4c@76": nil})
	r := scanHomebrew(context.Background(), env)
	if len(r.Items) != 1 {
		t.Fatalf("%+v", r.Items)
	}
	it := r.Items[0]
	if it.Level != item.Protected || !it.Has("provides_commands") || it.Action.Kind != item.Manual {
		t.Fatalf("autoremove offered although bun is on PATH: %+v", it)
	}
	if got := it.Action.CommandLine(); got != "HOMEBREW_NO_AUTOREMOVE=1 /bin/brew uninstall icu4c@76" {
		t.Errorf("manual command %q, want the library only", got)
	}
	if !strings.Contains(it.Reasons[len(it.Reasons)-1].Detail, "bun (bun, bunx)") {
		t.Errorf("reason %+v", it.Reasons)
	}
}

func TestHomebrewAutoremoveLibrariesAndUnlinkedCommands(t *testing.T) {
	// A library, and a keg-only formula whose command is not on PATH.
	env := brewWith(t, map[string][]string{"icu4c@76": nil, "openssl@3": {"openssl"}})
	it := scanHomebrew(context.Background(), env).Items[0]
	if it.Level != item.Review || it.Action.Kind != item.Command || strings.Join(it.Action.Argv, " ") != "/bin/brew autoremove" {
		t.Fatalf("%+v", it)
	}
}

func TestHomebrewAutoremoveOnlyCommands(t *testing.T) {
	env := brewWith(t, map[string][]string{"bun": {"+bun"}})
	it := scanHomebrew(context.Background(), env).Items[0]
	if it.Level != item.Protected || it.Action.Kind != item.Manual || len(it.Action.Argv) != 0 {
		t.Fatalf("%+v", it)
	}
}

func TestHomebrewAutoremoveWithoutCellar(t *testing.T) {
	env := brewWith(t, map[string][]string{"bun": {"+bun"}})
	inner := env.Output
	env.Output = func(ctx context.Context, e []string, argv ...string) ([]byte, error) {
		if strings.HasSuffix(strings.Join(argv, " "), "--cellar") {
			return nil, errors.New("no cellar")
		}
		return inner(ctx, e, argv...)
	}
	it := scanHomebrew(context.Background(), env).Items[0]
	if it.Level != item.Protected || !it.Has("unverified") || it.Action.Kind == item.Command {
		t.Fatalf("%+v", it)
	}
}

func TestHomebrewNothingToDo(t *testing.T) {
	env := fakeEnv(t, map[string]string{"brew autoremove -n": "", "brew cleanup --prune=all -n": ""})
	if r := scanHomebrew(context.Background(), env); len(r.Items) != 0 {
		t.Fatalf("%+v", r.Items)
	}
}

func TestDocker(t *testing.T) {
	df := `{"Active":"1","Reclaimable":"1.2GB (50%)","Size":"2.4GB","TotalCount":"5","Type":"Images"}
{"Active":"0","Reclaimable":"100MB (100%)","Size":"100MB","TotalCount":"2","Type":"Containers"}
{"Active":"1","Reclaimable":"5GB (100%)","Size":"5GB","TotalCount":"3","Type":"Local Volumes"}
{"Active":"0","Reclaimable":"300MB","Size":"300MB","TotalCount":"9","Type":"Build Cache"}`
	r := scanDocker(context.Background(), fakeEnv(t, map[string]string{"docker system df --format {{json .}}": df}))
	if len(r.Items) != 1 {
		t.Fatalf("%+v", r)
	}
	it := r.Items[0]
	// Volumes are never pruned, so their reclaimable bytes are not promised.
	if it.Frees != 1_600_000_000 || !it.UpTo || it.Level != item.Review || !strings.Contains(strings.Join(it.Action.Argv, " "), "system prune --force") {
		t.Fatalf("%+v", it)
	}
}

func TestDockerNotRunning(t *testing.T) {
	env := fakeEnv(t, map[string]string{"docker": ""})
	r := scanDocker(context.Background(), env)
	if len(r.Items) != 0 || len(r.Warnings) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestPackagesPipDisabledIsQuiet(t *testing.T) {
	env := fakeEnv(t, map[string]string{"pip3": ""})
	env.Output = func(context.Context, []string, ...string) ([]byte, error) {
		return nil, errors.New("pip3: ERROR: pip cache commands can not function since cache is disabled.")
	}
	if r := scanPython(context.Background(), env); len(r.Items)+len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestAndroid(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fixture's SDK tools are shell scripts")
	}
	env := fakeEnv(t, nil)
	sdk := filepath.Join(env.Home, "Library", "Android", "sdk")
	mkdir(t, sdk, "ndk", "27.0.1")
	mkdir(t, sdk, "system-images", "android-35", "google_apis", "arm64-v8a")
	mkdir(t, env.Home, ".android", "avd", "Pixel_9.avd")
	mkdir(t, env.Home, ".gradle", "caches", "9.5.0")
	mkdir(t, env.Home, ".gradle", "caches", "8.10.2")
	mkdir(t, env.Home, ".gradle", "caches", "modules-2")
	env.Workspace = &workspace.Index{
		GradleVersions: map[string][]string{"9.5.0": {"shop-app"}},
		NDKVersions:    map[string][]string{},
	}
	r := scanAndroid(context.Background(), env)
	kinds := map[string]item.Item{}
	for _, it := range r.Items {
		kinds[it.Name] = it
	}
	// Without the SDK's command-line tools nothing is removable.
	for _, name := range []string{"NDK 27.0.1", "System image android-35 google_apis arm64-v8a", "Emulator · Pixel_9"} {
		it, ok := kinds[name]
		if !ok || it.Selectable() || it.Action.Kind != item.Manual {
			t.Fatalf("%s: %+v", name, it)
		}
	}
	if g := kinds["Gradle 9.5.0 cache"]; g.Level != item.Review || !strings.Contains(g.Reasons[0].Detail, "shop-app") {
		t.Fatalf("used Gradle version should be Review naming shop-app: %+v", g)
	}
	if g := kinds["Gradle 8.10.2 cache"]; g.Level != item.Review {
		t.Fatalf("orphaned Gradle version should require review: %+v", g)
	}
	if g := kinds["Gradle dependency cache"]; g.Level != item.Review {
		t.Fatalf("Gradle modules-2 should be Review: %+v", g)
	}
	// With sdkmanager installed, packages go through it.
	tool := mkdir(t, sdk, "cmdline-tools", "latest", "bin")
	for _, n := range []string{"sdkmanager", "avdmanager"} {
		if err := os.WriteFile(filepath.Join(tool, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r = scanAndroid(context.Background(), env)
	for _, it := range r.Items {
		if it.Name == "NDK 27.0.1" && (!it.Selectable() || it.Action.Argv[1] != "--uninstall" || it.Action.Argv[2] != "ndk;27.0.1") {
			t.Fatalf("%+v", it)
		}
		if it.Name == "Emulator · Pixel_9" && strings.Join(it.Action.Argv[1:], " ") != "delete avd -n Pixel_9" {
			t.Fatalf("%+v", it)
		}
	}
	// Android Studio running makes SDK changes live.
	env.Running = func(n string) bool { return n == "studio" }
	for _, it := range scanAndroid(context.Background(), env).Items {
		if strings.HasPrefix(it.Name, "NDK") && it.Level != item.Live {
			t.Fatalf("%+v", it)
		}
	}
}

func TestNDKUsers(t *testing.T) {
	env := fakeEnv(t, nil)
	root := mkdir(t, env.Home, "code")
	env.Roots = []string{root}
	write := func(body string, parts ...string) {
		t.Helper()
		p := filepath.Join(append([]string{root}, parts...)...)
		mkdir(t, filepath.Dir(p))
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Flutter app on the SDK default, resolved from the Flutter SDK on PATH.
	flutterSDK := mkdir(t, env.Home, "flutter")
	write("", "..", "flutter", "bin", "flutter")
	kt := filepath.Join(flutterSDK, "packages", "flutter_tools", "gradle", "src", "main", "kotlin", "FlutterExtension.kt")
	mkdir(t, filepath.Dir(kt))
	if err := os.WriteFile(kt, []byte(`    val ndkVersion: String = "28.2.1"`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.LookPath = func(n string) (string, error) {
		if n == "flutter" {
			return filepath.Join(flutterSDK, "bin", "flutter"), nil
		}
		return "", os.ErrNotExist
	}
	write("", "shop_app", "android", "settings.gradle.kts")
	write("android {\n    ndkVersion = flutter.ndkVersion\n}\n", "shop_app", "android", "app", "build.gradle.kts")
	// Native app with a literal pin.
	write("", "notes", "settings.gradle")
	write("android {\n    ndkVersion \"27.0.1\"\n}\n", "notes", "app", "build.gradle")
	// React Native app on React Native's default; its node_modules is not walked.
	write("", "camera", "android", "settings.gradle")
	write("android {\n    ndkVersion rootProject.ext.ndkVersion\n}\n", "camera", "android", "app", "build.gradle")
	write("[versions]\nndkVersion = \"27.1.9\"\n", "camera", "node_modules", "react-native", "gradle", "libs.versions.toml")
	write("", "camera", "node_modules", "lib", "android", "settings.gradle")
	write("android { ndkVersion \"99.0.0\" }", "camera", "node_modules", "lib", "android", "app", "build.gradle")

	got := ndkUsers(env)
	want := map[string][]string{"28.2.1": {"shop_app"}, "27.0.1": {"notes"}, "27.1.9": {"camera"}}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for v, users := range want {
		if strings.Join(got[v], ",") != strings.Join(users, ",") {
			t.Fatalf("%s: got %v, want %v", v, got[v], users)
		}
	}

	// The scan names the users and keeps every NDK at review.
	sdk := filepath.Join(env.Home, "Library", "Android", "sdk")
	mkdir(t, sdk, "ndk", "27.0.1")
	mkdir(t, sdk, "ndk", "26.0.0")
	for _, it := range scanAndroid(context.Background(), env).Items {
		if !strings.HasPrefix(it.Name, "NDK") {
			continue
		}
		if it.Level != item.Review && it.Level != item.Protected {
			t.Fatalf("%s level %s", it.Name, it.Level)
		}
		text := fmt.Sprint(it.Reasons)
		if it.Name == "NDK 27.0.1" && !strings.Contains(text, "used by notes") {
			t.Fatalf("%s: %s", it.Name, text)
		}
		if it.Name == "NDK 26.0.0" && !strings.Contains(text, "no scanned project names this version") {
			t.Fatalf("%s: %s", it.Name, text)
		}
	}
}

func TestLinuxNeverRunsSudo(t *testing.T) {
	env := fakeEnv(t, map[string]string{
		"apt-get -s autoremove":   "Remv libfoo1 [1.0]\nRemv libbar2 [2.0]\n",
		"journalctl --disk-usage": "Archived and active journals take up 1.2G in the file system.\n",
	})
	r := scanLinux(context.Background(), env)
	if len(r.Items) == 0 {
		t.Fatal("no items")
	}
	for _, it := range r.Items {
		if it.Selectable() || it.Action.Kind != item.Manual || it.Action.Argv[0] != "sudo" {
			t.Fatalf("root commands must be shown only: %+v", it)
		}
	}
}

func TestAutoremoveNames(t *testing.T) {
	got := autoremoveNames("==> Would autoremove 2 unneeded formulae:\nicu4c@76\npython@3.12\n==> Other\nnot-me\n")
	if strings.Join(got, ",") != "icu4c@76,python@3.12" {
		t.Fatal(got)
	}
}

func TestUvCacheIsLiveWhileUvRuns(t *testing.T) {
	env := fakeEnv(t, nil)
	dir := mkdir(t, env.Home, ".cache", "uv")
	env.LookPath = func(n string) (string, error) {
		if n == "uv" {
			return "/bin/uv", nil
		}
		return "", errors.New("no")
	}
	env.Output = func(context.Context, []string, ...string) ([]byte, error) { return []byte(dir + "\n"), nil }
	it := scanPython(context.Background(), env).Items[0]
	if it.Level != item.Review || !slices.Contains(it.Action.Env, "UV_LOCK_TIMEOUT=10") {
		t.Fatalf("idle uv: %+v", it)
	}
	for _, name := range []string{"uv", "uvx"} {
		env.Running = func(n string) bool { return n == name }
		if it := scanPython(context.Background(), env).Items[0]; it.Level != item.Live || !it.Has("uv_running") {
			t.Fatalf("%s running: %+v", name, it)
		}
	}
}

func hfEnv(t *testing.T, answers map[string]string) *Env {
	env := fakeEnv(t, answers)
	hub := mkdir(t, env.Home, ".cache", "huggingface", "hub")
	answers["hf version"] = "version=2.4.0\n"
	env.LookPath = func(n string) (string, error) {
		if n == "hf" {
			return "/bin/hf", nil
		}
		return "", errors.New("no")
	}
	env.Output = func(_ context.Context, _ []string, argv ...string) ([]byte, error) {
		key := strings.ReplaceAll(strings.TrimPrefix(strings.Join(argv, " "), "/bin/"), " --cache-dir="+hub, "")
		if out, ok := answers[key]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("no answer for " + key)
	}
	return env
}

const hfPruneBlobs = `{"dry_run": true, "revisions": 0, "incomplete": 0, "shared_blobs": 2, "size": "4.7G"}`

func TestHuggingFaceUsesHfCache(t *testing.T) {
	env := hfEnv(t, map[string]string{
		"hf cache prune --dry-run --format json": hfPruneBlobs,
		"hf cache ls --format json":              `[{"id": "model/Systran/faster-whisper-small", "repo_id": "Systran/faster-whisper-small", "repo_type": "model", "size": "486.2M", "last_accessed": "4 weeks ago", "refs": ["main"]}]`,
	})
	mkdir(t, env.Home, ".cache", "huggingface", "hub", "models--Systran--faster-whisper-small")
	r := scanHuggingFace(context.Background(), env)
	if len(r.Items) != 2 || len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
	hub := filepath.Join(env.Home, ".cache", "huggingface", "hub")
	prune, repo := r.Items[0], r.Items[1]
	if prune.Level != item.Review || prune.Frees != 4_700_000_000 || !slices.Equal(prune.Action.Argv, []string{"/bin/hf", "cache", "prune", "--cache-dir=" + hub, "--yes"}) || prune.Auto() {
		t.Fatalf("prune: %+v", prune)
	}
	if repo.Level != item.Review || !repo.UpTo || repo.Frees != 486_200_000 || repo.Note != "last used 4 weeks ago" ||
		!slices.Equal(repo.Action.Argv, []string{"/bin/hf", "cache", "rm", "--cache-dir=" + hub, "model/Systran/faster-whisper-small", "--yes"}) ||
		repo.Path != filepath.Join(hub, "models--Systran--faster-whisper-small") {
		t.Fatalf("repo: %+v", repo)
	}
	env.Procs = &procs.Table{OpenIncomplete: true}
	guarded := scanHuggingFace(context.Background(), env)
	if len(guarded.Items) != 2 {
		t.Fatal(guarded)
	}
	for _, it := range guarded.Items {
		if it.Selectable() || !it.Has("incomplete_process_check") {
			t.Fatal(it)
		}
	}
}

// A revision without a ref may be pinned by commit hash, and an incomplete
// file may be a download in progress: prune is then for the user to decide.
func TestHuggingFacePruneOfRevisionsOrDownloadsIsReview(t *testing.T) {
	for _, prune := range []string{
		`{"dry_run": true, "revisions": 1, "incomplete": 0, "shared_blobs": 0, "size": "665.0"}`,
		`{"dry_run": true, "revisions": 0, "incomplete": 1, "shared_blobs": 2, "size": "4.7G"}`,
	} {
		env := hfEnv(t, map[string]string{"hf cache prune --dry-run --format json": prune, "hf cache ls --format json": `[]`})
		r := scanHuggingFace(context.Background(), env)
		if len(r.Items) != 1 || r.Items[0].Level != item.Review || r.Items[0].Auto() {
			t.Fatalf("%s: %+v", prune, r)
		}
	}
}

func TestHuggingFaceNothingToPrune(t *testing.T) {
	for _, prune := range []string{`{"dry_run": true, "revisions": 0, "incomplete": 0, "shared_blobs": 0, "size": "0.0"}`, ""} {
		env := hfEnv(t, map[string]string{"hf cache prune --dry-run --format json": prune, "hf cache ls --format json": `[]`})
		if r := scanHuggingFace(context.Background(), env); len(r.Items)+len(r.Warnings) != 0 {
			t.Fatalf("%q: %+v", prune, r)
		}
	}
}

func TestHuggingFaceWithoutACacheOrBeforeHf2AsksNothing(t *testing.T) {
	env := fakeEnv(t, map[string]string{"hf": ""})
	env.Output = func(context.Context, []string, ...string) ([]byte, error) {
		t.Fatal("hf must not run without a cache folder")
		return nil, nil
	}
	if r := scanHuggingFace(context.Background(), env); len(r.Items)+len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
	old := hfEnv(t, map[string]string{})
	old.Output = func(_ context.Context, _ []string, argv ...string) ([]byte, error) {
		if strings.Join(argv[1:], " ") == "version" {
			return []byte("1.5.0\n"), nil
		}
		t.Fatalf("an hf without prune --format must not be asked: %v", argv)
		return nil, nil
	}
	if r := scanHuggingFace(context.Background(), old); len(r.Items)+len(r.Warnings) != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestHuggingFaceReposSurviveAFailedPrune(t *testing.T) {
	env := hfEnv(t, map[string]string{
		"hf cache prune --dry-run --format json": `About to delete`,
		"hf cache ls --format json":              `[{"id": "model/a/b", "repo_id": "a/b", "repo_type": "model", "size": "1.0G"}]`,
	})
	if r := scanHuggingFace(context.Background(), env); len(r.Items) != 1 || len(r.Warnings) != 1 {
		t.Fatalf("%+v", r)
	}
}

func TestHubCacheResolvesLikeHuggingfaceHub(t *testing.T) {
	vars := map[string]string{}
	env := &Env{Home: "/h", Getenv: func(k string) string { return vars[k] }}
	cases := []struct {
		set  map[string]string
		want string
	}{
		{map[string]string{}, "/h/.cache/huggingface/hub"},
		{map[string]string{"XDG_CACHE_HOME": "/x"}, "/x/huggingface/hub"},
		{map[string]string{"HF_HOME": "~/hf"}, "/h/hf/hub"},
		{map[string]string{"HUGGINGFACE_HUB_CACHE": "$DATA/legacy", "DATA": "/d"}, "/d/legacy"},
		{map[string]string{"HF_HUB_CACHE": "~/.cache/huggingface/hub", "HF_HOME": "/ignored"}, "/h/.cache/huggingface/hub"},
	}
	for _, c := range cases {
		vars = c.set
		if got := hubCache(env); got != filepath.FromSlash(c.want) {
			t.Errorf("%v: %s, want %s", c.set, got, c.want)
		}
	}
}

func TestAgentsAreShownNeverActedOn(t *testing.T) {
	env := fakeEnv(t, nil)
	mkdir(t, env.Home, ".claude", "projects", "-Users-me-dev-shop")
	mkdir(t, env.Home, "Library", "Application Support", "Code", "User", "globalStorage", "saoudrizwan.claude-dev", "tasks", "1")
	mkdir(t, env.Home, "Library", "Application Support", "Claude", "vm_bundles", "claudevm.bundle")
	if err := os.WriteFile(filepath.Join(env.Home, ".claude", "settings.json"), []byte(`{"cleanupPeriodDays": 7}`), 0o644); err != nil {
		t.Fatal(err)
	}
	byName := map[string]item.Item{}
	for _, it := range scanAgents(context.Background(), env).Items {
		if it.Selectable() || it.Category != item.Agents || it.Level != item.Protected {
			t.Fatalf("shown only: %+v", it)
		}
		byName[it.Name] = it
	}
	if len(byName) != 3 {
		t.Fatalf("only what exists: %+v", byName)
	}
	if it := byName["Claude Code transcripts"]; it.Note != "kept 7 days (cleanupPeriodDays)" || it.Action.Kind != item.Manual {
		t.Fatalf("%+v", it)
	}
	if it := byName["Cline tasks (Code)"]; it.Action.How != "Cline › History: delete tasks" {
		t.Fatalf("%+v", it)
	}
	if it := byName["Claude app VM bundle"]; it.Action.Kind != item.None {
		t.Fatalf("no documented cleanup: %+v", it)
	}
}

func TestAgentsFollowTheirHomeVariables(t *testing.T) {
	env := fakeEnv(t, nil)
	codex := filepath.Join(t.TempDir(), "codex")
	mkdir(t, codex, "sessions", "2026")
	env.Getenv = func(k string) string {
		if k == "CODEX_HOME" {
			return codex
		}
		return ""
	}
	r := scanAgents(context.Background(), env)
	if len(r.Items) != 1 || r.Items[0].Path != filepath.Join(codex, "sessions") {
		t.Fatalf("%+v", r.Items)
	}
	if r.Items[0].Note != "" {
		t.Fatalf("no Claude note on Codex: %+v", r.Items[0])
	}
}

func TestPacmanCacheAndOrphansAreShownWithTheirCommands(t *testing.T) {
	env := fakeEnv(t, nil)
	cache := mkdir(t, env.Home, "pkg")
	answers := map[string]string{
		"pacman-conf CacheDir":         cache + "\n",
		"paccache -d --nocolor":        "==> Candidate packages:\nfoo-1.0-1-x86_64.pkg.tar.zst\n\n==> finished dry run: 1 candidates (disk space saved: 345.67 MiB)\n",
		"pacman -Qdtq":                 "libfoo\npython-bar\n",
		"pacman -Qi libfoo python-bar": "Name            : libfoo\nInstalled Size  : 1.50 MiB\n\nName            : python-bar\nInstalled Size  : 512.00 KiB\n",
	}
	env.LookPath = func(n string) (string, error) {
		if n == "pacman" || n == "pacman-conf" || n == "paccache" {
			return "/bin/" + n, nil
		}
		return "", errors.New("not found")
	}
	env.Output = func(_ context.Context, _ []string, argv ...string) ([]byte, error) {
		if out, ok := answers[strings.TrimPrefix(strings.Join(argv, " "), "/bin/")]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("no answer")
	}
	byKind := map[string]item.Item{}
	for _, it := range scanLinux(context.Background(), env).Items {
		if it.Selectable() || it.Action.Argv[0] != "sudo" {
			t.Fatalf("root commands are shown only: %+v", it)
		}
		byKind[it.Kind] = it
	}
	if c := byKind["pacman-cache"]; c.Path != cache || c.Bytes != parseSize("345.67 MiB") || strings.Join(c.Action.Argv, " ") != "sudo paccache -r" {
		t.Fatalf("%+v", c)
	}
	if o := byKind["pacman-orphans"]; o.Name != "Orphaned packages (2)" || o.Bytes != 1.5*(1<<20)+512*(1<<10) || strings.Join(o.Action.Argv, " ") != "sudo pacman -Rns libfoo python-bar" {
		t.Fatalf("%+v", o)
	}
	answers["paccache -d --nocolor"] = "==> no candidate packages found for pruning\n"
	delete(answers, "pacman -Qdtq")
	if r := scanLinux(context.Background(), env); len(r.Items) != 0 {
		t.Fatalf("nothing to prune, no orphans: %+v", r.Items)
	}
	answers["paccache -d --nocolor"] = "something else\n"
	if r := scanLinux(context.Background(), env); len(r.Items) != 1 || !r.Items[0].UpTo || r.Items[0].Bytes != 4096 {
		t.Fatalf("unreadable dry run: measured, as a ceiling: %+v", r.Items)
	}
}

func TestWorktreeRecheckRejectsNewChanges(t *testing.T) {
	env := fakeEnv(t, nil)
	main := mkdir(t, env.Home, "main")
	wt := filepath.Join(env.Home, "worktree")
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	git(main, "init", "-q")
	git(main, "-c", "user.email=test@example.org", "-c", "user.name=Test", "commit", "--no-gpg-sign", "--allow-empty", "-m", "initial")
	git(main, "worktree", "add", "--detach", wt)
	ctx := context.Background()
	clean := workspace.InspectWorktree(ctx, wt)
	if clean == nil {
		t.Fatal("missing worktree")
	}
	env.Workspace = &workspace.Index{Worktrees: []*workspace.Worktree{clean}}
	env.CheckPath = wt
	if items := scanWorktrees(ctx, env).Items; len(items) != 1 || !items[0].Selectable() {
		t.Fatal(items)
	}
	if err := os.WriteFile(filepath.Join(wt, "unsaved.txt"), []byte("important"), 0600); err != nil {
		t.Fatal(err)
	}
	if items := scanWorktrees(ctx, env).Items; len(items) != 1 || items[0].Selectable() {
		t.Fatal(items)
	}
}

func TestPipDoesNotClaimSelfcheck(t *testing.T) {
	answers := map[string]string{}
	env := fakeEnv(t, answers)
	cache := mkdir(t, env.Home, "pip")
	answers["pip3 cache dir"] = cache
	mkdir(t, cache, "selfcheck")
	ctx := context.Background()
	if items := scanPython(ctx, env).Items; len(items) != 0 {
		t.Fatalf("selfcheck offered: %+v", items)
	}
	mkdir(t, cache, "http-v2")
	mkdir(t, cache, "wheels")
	items := scanPython(ctx, env).Items
	if len(items) != 1 || items[0].Frees != 8192 || !items[0].UpTo || items[0].Path != cache {
		t.Fatal(items)
	}
}

func TestAutomaticCleanupRequiresPositiveEvidence(t *testing.T) {
	env := fakeEnv(t, nil)
	dir := mkdir(t, env.Home, "cache")
	for _, kind := range []string{"new-kind", "pytest-cache", "go-mod-cache", "dart-tool", "python-venv", "pnpm-store", "uv-cache", "apple-cache", "xcode-derived-data", "node_modules", "flutter-build"} {
		it, ok := build(env, spec{kind: kind, path: dir, level: item.Safe, regrows: true})
		if !ok || it.Level != item.Review || it.Auto() || len(it.Reasons) == 0 {
			t.Fatal(it)
		}
	}
	s := spec{kind: "xcode-derived-data", path: dir, sharedCompilerCache: true}
	it, ok := build(env, s)
	if !ok || !it.Auto() {
		t.Fatal(it)
	}
	env.Procs = &procs.Table{OpenIncomplete: true}
	if it, _ := build(env, s); it.Selectable() || !it.Has("incomplete_process_check") {
		t.Fatal(it)
	}
	env.Procs = nil
	for _, m := range []Measured{{Bytes: 1, Frees: 1, Repo: true}, {Bytes: 1, Frees: 1, Unreadable: true}} {
		env.Measure = func(string) Measured { return m }
		if it, _ := build(env, s); it.Level != item.Protected || it.Selectable() {
			t.Fatal(it)
		}
	}
}

func TestCommandCannotAutoCleanCheckout(t *testing.T) {
	env := fakeEnv(t, nil)
	env.Measure = func(string) Measured { return Measured{Bytes: 99, Frees: 99, Repo: true} }
	it, ok := build(env, spec{kind: "golangci-lint-cache", argv: []string{"golangci-lint", "cache", "clean"}, path: env.Home})
	if !ok || it.Selectable() || !it.Has("nested_repository") {
		t.Fatal(it)
	}
}
