package module

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Polyglot() Module {
	return Module{ID: "polyglot", Name: "Languages & Caches", Scan: scanPolyglot}
}

func scanPolyglot(ctx context.Context, env *Env) Result {
	var r Result
	now := env.Clock()

	// 1. .NET / NuGet
	nugetDir := env.Getenv("NUGET_PACKAGES")
	if nugetDir == "" {
		nugetDir = filepath.Join(env.Home, ".nuget", "packages")
	}
	if isDir(nugetDir) {
		s := spec{
			source: "polyglot", category: item.Packages, kind: "nuget-cache",
			name: "NuGet package cache", path: nugetDir, level: item.Review,
			explain: "Downloaded .NET NuGet packages shared across C#/F# projects.",
			regen:   "dotnet restore (network)", regrows: true,
		}
		if dotnet, err := env.LookPath("dotnet"); err == nil {
			s.argv = []string{dotnet, "nuget", "locals", "all", "--clear"}
		}
		if it, ok := build(env, s); ok {
			it.Add("shared_cache", item.Review, "shared by every .NET project on this machine")
			if ps := env.AnyRunning("dotnet", "msbuild"); len(ps) > 0 {
				it.Add("dotnet_running", item.Live, ".NET/MSBuild is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	// 2. PHP / Composer
	if composer, err := env.LookPath("composer"); err == nil {
		dir := env.Getenv("COMPOSER_CACHE_DIR")
		if dir == "" {
			dir = userCacheDir(env, "composer")
		}
		if !isDir(dir) {
			dir = filepath.Join(env.Home, ".composer", "cache")
		}
		if isDir(dir) {
			if it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: "composer-cache",
				name: "Composer cache", path: dir,
				argv:    []string{composer, "clear-cache", "--no-interaction"},
				explain: "Downloaded PHP packages and metadata cached by Composer.",
				regen:   "composer install (network)", regrows: true,
			}); ok {
				if ps := env.AnyRunning("composer"); len(ps) > 0 {
					it.Add("composer_running", item.Live, "composer is running")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	// 3. C / C++ / Zig / Bazel / Conan / vcpkg
	if ccache, err := env.LookPath("ccache"); err == nil {
		dir := env.Getenv("CCACHE_DIR")
		if dir == "" {
			if b, err := env.Output(ctx, nil, ccache, "--get-config", "cache_dir"); err == nil {
				dir = firstLine(b)
			}
		}
		if dir == "" {
			dir = userCacheDir(env, "ccache")
		}
		if isDir(dir) {
			if it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: "ccache",
				name: "ccache compiler cache", path: dir,
				argv:    []string{ccache, "-C"},
				explain: "Cached C/C++ object files reused across compilations.",
				regen:   "ccache refills automatically as you compile", regrows: true,
			}); ok {
				if ps := env.AnyRunning("ccache", "clang", "clang++", "gcc", "g++"); len(ps) > 0 {
					it.Add("ccache_running", item.Live, "C/C++ compiler is running ("+procs.FormatList(ps, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	for _, zigCache := range uniqueDirs(filepath.Join(env.Home, ".cache", "zig"), userCacheDir(env, "zig")) {
		if !isDir(zigCache) {
			continue
		}
		if it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: "zig-cache",
			name: "Zig global cache", path: zigCache,
			explain: "Compiled artifacts and downloaded Zig packages.",
			regen:   "zig build", regrows: true,
		}); ok {
			if ps := env.AnyRunning("zig"); len(ps) > 0 {
				it.Add("zig_running", item.Live, "zig is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	for _, extra := range []struct {
		dir, kind, name, procName, explain, regen string
		level                                     item.Level
	}{
		{userCacheDir(env, "arduino"), "arduino-cache", "Arduino build & board cache", "arduino-cli", "Cached Arduino cores, libraries and build outputs.", "the next Arduino compile", item.Safe},
		{userCacheDir(env, "dotslash"), "dotslash-cache", "DotSlash binary cache", "dotslash", "Downloaded tool binaries cached by Meta DotSlash.", "re-downloaded on next dotslash invocation", item.Safe},
		{filepath.Join(env.Home, ".terraform.d", "plugin-cache"), "terraform-cache", "Terraform provider plugin cache", "terraform", "Cached Terraform/OpenTofu provider binaries.", "terraform init (network)", item.Review},
		{filepath.Join(env.Home, ".cabal", "store"), "cabal-store", "Haskell Cabal package store", "cabal", "Compiled Haskell packages in ~/.cabal/store.", "cabal build (slow once)", item.Review},
		{filepath.Join(env.Home, ".opam", "download-cache"), "opam-cache", "OCaml opam download cache", "opam", "Cached OCaml source tarballs kept by opam.", "opam install (network)", item.Safe},
		{filepath.Join(env.Home, ".julia", "compiled"), "julia-compiled", "Julia precompiled cache", "julia", "Precompiled Julia package images.", "Julia precompiles automatically on next import", item.Safe},
		{userCacheDir(env, "mise"), "mise-cache", "mise download cache", "mise", "Cached tool downloads kept by mise.", "mise install (network)", item.Safe},
	} {
		if !isDir(extra.dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: extra.kind, name: extra.name, path: extra.dir,
			level: extra.level, explain: extra.explain, regen: extra.regen, regrows: true,
		}); ok {
			if ps := env.AnyRunning(extra.procName); len(ps) > 0 {
				it.Add(extra.procName+"_running", item.Live, extra.procName+" is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if arduino15 := arduino15Dir(env); isDir(arduino15) {
		arduinoProcs := env.AnyRunning("arduino-cli", "Arduino IDE", "arduino-ide")
		if staging := filepath.Join(arduino15, "staging"); isDir(staging) {
			if it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: "arduino15-staging",
				name: "Arduino15 staging archives", path: staging, level: item.Safe,
				explain: "Downloaded Arduino board core and library archives kept after installation.",
				regen:   "Arduino IDE / arduino-cli re-downloads archives if needed (network)", regrows: true,
			}); ok {
				if len(arduinoProcs) > 0 {
					it.Add("arduino_running", item.Live, "Arduino is running ("+procs.FormatList(arduinoProcs, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
		if pkgs := filepath.Join(arduino15, "packages"); isDir(pkgs) {
			if it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: "arduino15-packages",
				name: "Arduino15 board toolchains", path: pkgs, level: item.Review,
				explain: "Installed Arduino board cores, compilers and flashing toolchains.",
				regen:   "Arduino IDE Board Manager / arduino-cli core install (network)",
			}); ok {
				it.Add("installed_toolchains", item.Review, "installed board cores and toolchains; removing requires re-downloading via Board Manager")
				if len(arduinoProcs) > 0 {
					it.Add("arduino_running", item.Live, "Arduino is running ("+procs.FormatList(arduinoProcs, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	if bazelCache := userCacheDir(env, "bazel"); isDir(bazelCache) {
		if it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: "bazel-cache",
			name: "Bazel cache", path: bazelCache, level: item.Review,
			explain: "Bazel output bases, external repositories and action caches.",
			regen:   "bazel build (slow once)", regrows: true,
		}); ok {
			it.Add("shared_cache", item.Review, "shared Bazel output bases; rebuilding large workspaces takes time")
			if ps := env.AnyRunning("bazel", "bazelisk"); len(ps) > 0 {
				it.Add("bazel_running", item.Live, "Bazel is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	if conanCache := filepath.Join(env.Home, ".conan2", "p"); isDir(conanCache) {
		if it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: "conan-cache",
			name: "Conan C/C++ cache", path: conanCache, level: item.Review,
			explain: "Downloaded and built C/C++ packages managed by Conan 2.",
			regen:   "conan install (network)",
		}); ok {
			if ps := env.AnyRunning("conan"); len(ps) > 0 {
				it.Add("conan_running", item.Live, "conan is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// 4. Ruby / Elixir global caches
	if hexCache := filepath.Join(env.Home, ".hex", "packages"); isDir(hexCache) {
		if it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: "hex-cache",
			name: "Elixir Hex package cache", path: hexCache,
			explain: "Downloaded Elixir/Erlang package tarballs cached by Hex.",
			regen:   "mix deps.get (network)", regrows: true,
		}); ok {
			if ps := env.AnyRunning("beam.smp", "mix"); len(ps) > 0 {
				it.Add("mix_running", item.Live, "Elixir/Mix is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	if env.OS != "darwin" {
		if pod, err := env.LookPath("pod"); err == nil {
			dir := env.Getenv("CP_CACHE_DIR")
			if dir == "" {
				dir = userCacheDir(env, "CocoaPods")
			}
			if isDir(dir) {
				if it, ok := build(env, spec{
					source: "polyglot", category: item.Packages, kind: "cocoapods-cache", name: "CocoaPods cache", path: dir,
					argv: []string{pod, "cache", "clean", "--all"}, env: Quiet,
					explain: "Downloaded pod sources CocoaPods copies into projects.",
					regen:   "pod install (network)",
				}); ok {
					r.Items = append(r.Items, it)
				}
			}
		}
	}

	// 5. Browser automation caches (Playwright, Puppeteer, Cypress) — cross-referenced against projects!
	r.Items = append(r.Items, scanBrowserCaches(env)...)

	// 6. IDE & Editor caches (JetBrains old versions vs current, VS Code / Cursor / Windsurf)
	r.Items = append(r.Items, scanIDECaches(env)...)

	// 7. Polyglot project artifacts (.NET, PHP, Ruby, SwiftPM on non-darwin, CMake, Zig, Elixir, Godot, Unity)
	if env.Workspace != nil {
		for _, p := range env.Workspace.Projects {
			if env.Workspace.InsideWorktree(p.Path) {
				continue
			}
			r.Items = append(r.Items, scanPolyglotProject(ctx, env, p, now)...)
		}
	}
	return r
}

func arduino15Dir(env *Env) string {
	switch env.OS {
	case "darwin":
		return filepath.Join(env.Home, "Library", "Arduino15")
	case "windows":
		return userCacheDir(env, "Arduino15")
	default:
		return filepath.Join(env.Home, ".arduino15")
	}
}

func uniqueDirs(dirs ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dirs {
		c := filepath.Clean(d)
		if d != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func scanBrowserCaches(env *Env) []item.Item {
	var out []item.Item
	pwDir := env.Getenv("PLAYWRIGHT_BROWSERS_PATH")
	if pwDir == "" || pwDir == "0" {
		pwDir = userCacheDir(env, "ms-playwright")
	}
	var pwUsers, pupUsers, cypUsers []string
	if env.Workspace != nil {
		pwUsers = env.Workspace.UsesPlaywright
		pupUsers = env.Workspace.UsesPuppeteer
		cypUsers = env.Workspace.UsesCypress
	}
	for _, b := range []struct {
		dir, kind, name, regen string
		users                  []string
		procNames              []string
	}{
		{pwDir, "playwright-browsers", "Playwright browser binaries", "npx playwright install (network)", pwUsers, []string{"playwright", "chromium", "chrome-headless-shell"}},
		{filepath.Join(env.Home, ".cache", "puppeteer"), "puppeteer-browsers", "Puppeteer browser binaries", "npx puppeteer browsers install (network)", pupUsers, []string{"chrome", "chromium"}},
		{userCacheDir(env, "Cypress"), "cypress-cache", "Cypress binary cache", "npx cypress install (network)", cypUsers, []string{"Cypress", "cypress"}},
	} {
		if !isDir(b.dir) {
			continue
		}
		lvl := item.Safe
		if len(b.users) > 0 {
			lvl = item.Review
		}
		it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: b.kind, name: b.name, path: b.dir,
			level:   lvl,
			explain: "Downloaded headless browser binaries for automated testing.",
			regen:   b.regen,
		})
		if !ok {
			continue
		}
		if len(b.users) > 0 {
			it.Add("used_by_projects", item.Review, "used by "+list(b.users, 4))
		} else if env.Workspace != nil {
			it.Note = joinNote(it.Note, "no scanned project lists this test runner")
		}
		if ps := env.ProcsInside(b.dir); len(ps) > 0 {
			it.Add("browser_live", item.Live, "browser binary running ("+procs.FormatList(ps, 2)+")")
		}
		out = append(out, it)
	}
	return out
}

var reJetBrainsVer = regexp.MustCompile(`^([A-Za-z]+)([0-9]+\.[0-9]+.*)$`)

func scanIDECaches(env *Env) []item.Item {
	var out []item.Item

	// JetBrains caches: detect older versions vs latest per product!
	jbBase := userCacheDir(env, "JetBrains")
	if isDir(jbBase) {
		dirs := subdirs(jbBase)
		byProduct := map[string][]string{}
		for _, d := range dirs {
			base := filepath.Base(d)
			if m := reJetBrainsVer.FindStringSubmatch(base); m != nil {
				byProduct[m[1]] = append(byProduct[m[1]], base)
			}
		}
		latest := map[string]string{}
		for prod, vers := range byProduct {
			sort.Strings(vers)
			latest[prod] = vers[len(vers)-1]
		}
		jbProcs := env.AnyRunning("idea", "goland", "pycharm", "webstorm", "clion", "rider", "rubymine", "phpstorm", "datagrip", "studio", "rustrover")
		for _, d := range dirs {
			base := filepath.Base(d)
			isOld := false
			if m := reJetBrainsVer.FindStringSubmatch(base); m != nil {
				if l := latest[m[1]]; l != "" && l != base {
					isOld = true
				}
			}
			lvl := item.Review
			if isOld {
				lvl = item.Safe
			}
			it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: "jetbrains-cache",
				name: "JetBrains cache · " + base, path: d, level: lvl,
				explain: "IDE indexes, caches and bytecode analysis for " + base + ".",
				regen:   "the IDE re-indexes automatically when opened", regrows: !isOld,
			})
			if !ok {
				continue
			}
			if isOld {
				it.Note = joinNote(it.Note, "older version superseded by a newer JetBrains IDE cache")
			} else {
				it.Add("active_ide_cache", item.Review, "current IDE version cache; deleting triggers full project re-indexing")
				if len(jbProcs) > 0 {
					it.Add("ide_running", item.Live, "JetBrains IDE running ("+procs.FormatList(jbProcs, 2)+")")
				}
			}
			out = append(out, it)
		}
	}

	// VS Code / Cursor / Windsurf cached VSIXs and logs
	for _, ed := range editors(env) {
		if !isDir(ed.dir) {
			continue
		}
		procName := editorProcName(ed.name)
		running := env.AnyRunning(procName)
		for _, sub := range []struct{ rel, kind, label, explain string }{
			{"CachedExtensionVSIXs", "editor-vsix-cache", "cached extension downloads", "Old downloaded .vsix extension packages already unpacked."},
			{"CachedData", "editor-cached-data", "V8 bytecode cache", "Compiled V8 bytecode caches for editor versions."},
			{"logs", "editor-logs", "logs", "Historical editor session logs."},
		} {
			dir := filepath.Join(ed.dir, sub.rel)
			if !isDir(dir) {
				continue
			}
			it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: sub.kind,
				name: ed.name + " · " + sub.label, path: dir,
				explain: sub.explain, regen: "recreated automatically by " + ed.name, regrows: true,
			})
			if !ok {
				continue
			}
			if sub.rel != "CachedExtensionVSIXs" && len(running) > 0 {
				it.Add("editor_running", item.Live, ed.name+" is running ("+procs.FormatList(running, 2)+")")
			}
			out = append(out, it)
		}
	}
	return out
}

func editorProcName(name string) string {
	switch name {
	case "Code", "Code - Insiders":
		return "Electron"
	case "Cursor":
		return "Cursor"
	case "Windsurf":
		return "Windsurf"
	case "VSCodium":
		return "codium"
	}
	return name
}

func scanPolyglotProject(ctx context.Context, env *Env, p *workspace.Project, now time.Time) []item.Item {
	var out []item.Item
	projProcs := env.ProcsInside(p.Path)
	addArt := func(rel, kind, explain, regen string, baseLevel item.Level, generic, ephemeral bool) {
		dir := filepath.Join(p.Path, filepath.FromSlash(rel))
		if !isDir(dir) {
			return
		}
		if generic && p.InGit && env.Workspace.IsGitTracked(ctx, p.GitRoot, dir) {
			return
		}
		it, ok := build(env, spec{
			source: "polyglot", category: item.Packages, kind: kind,
			name: p.Name + " · " + rel, path: dir, level: baseLevel,
			explain: explain, regen: regen,
		})
		if !ok {
			return
		}
		if !ephemeral && p.ActiveWithin(7*24*time.Hour, now) {
			it.Add("recent_project", item.Review, "project changed in the last 7 days")
		}
		if len(projProcs) > 0 {
			it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(projProcs, 2)+")")
		}
		out = append(out, it)
	}

	if p.HasEco(workspace.EcoDotNet) {
		addArt("bin", "dotnet-bin", ".NET compiled output directory.", "dotnet build", item.Safe, true, false)
		addArt("obj", "dotnet-obj", ".NET intermediate object and restore cache.", "dotnet build", item.Safe, true, true)
	}
	if p.HasEco(workspace.EcoPHP) && p.Entries["composer.lock"] {
		addArt("vendor", "composer-vendor", "Installed PHP Composer dependencies.", "composer install", item.Safe, true, false)
	}
	if p.HasEco(workspace.EcoRuby) && p.Entries["Gemfile.lock"] {
		addArt("vendor/bundle", "bundler-vendor", "Installed Ruby Bundler gems.", "bundle install", item.Safe, true, false)
	}
	if p.HasEco(workspace.EcoZig) {
		addArt(".zig-cache", "zig-project-cache", "Zig local build cache.", "zig build", item.Safe, false, true)
		addArt("zig-out", "zig-out", "Zig build output.", "zig build", item.Review, true, false)
	}
	if p.HasEco(workspace.EcoElixir) {
		addArt("_build", "elixir-build", "Elixir Mix compiled BEAM artifacts.", "mix compile", item.Safe, false, false)
		if p.Entries["mix.lock"] {
			addArt("deps", "elixir-deps", "Elixir Mix fetched dependencies.", "mix deps.get", item.Safe, true, false)
		}
	}
	if p.HasEco(workspace.EcoCMake) {
		if entries, err := os.ReadDir(p.Path); err == nil {
			for _, e := range entries {
				if e.IsDir() && strings.HasPrefix(e.Name(), "cmake-build-") {
					addArt(e.Name(), "cmake-build", "CMake build output directory.", "cmake --build", item.Safe, false, false)
				}
			}
		}
	}
	if p.HasEco(workspace.EcoGodot) {
		addArt(".godot", "godot-cache", "Godot imported assets and shader cache.", "re-imported when opening project in Godot", item.Review, false, false)
	}
	if p.HasEco(workspace.EcoUnity) {
		dir := filepath.Join(p.Path, "Library")
		if isDir(dir) {
			if it, ok := build(env, spec{
				source: "polyglot", category: item.Packages, kind: "unity-library",
				name: p.Name + " · Library", path: dir, level: item.Review,
				explain: "Unity imported asset cache. Rebuildable, but re-importing large projects can take many minutes.",
				regen:   "re-imported automatically when opened in Unity",
			}); ok {
				it.Add("slow_rebuild", item.Review, "re-importing Unity assets can take minutes")
				if ps := env.AnyRunning("Unity"); len(ps) > 0 {
					it.Add("unity_running", item.Live, "Unity Editor is running")
				}
				out = append(out, it)
			}
		}
	}
	if p.HasEco(workspace.EcoSwift) && env.OS != "darwin" {
		addArt(".build", "swiftpm-build", "Swift Package Manager build output.", "swift build", item.Safe, false, false)
	}
	return out
}
