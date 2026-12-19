package module

import (
	"context"
	"os"
	"path/filepath"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Flutter() Module {
	return Module{ID: "flutter", Name: "Flutter & Dart", Scan: scanFlutter}
}

func scanFlutter(ctx context.Context, env *Env) Result {
	var r Result
	dartActive := env.AnyRunning("dart", "flutter")

	if env.Workspace != nil {
		for _, p := range env.Workspace.Projects {
			if (!p.HasEco(workspace.EcoFlutter) && !p.HasEco(workspace.EcoDart)) || env.Workspace.InsideWorktree(p.Path) {
				continue
			}
			projProcs := env.ProcsInside(p.Path)
			for _, art := range []struct {
				rel, kind, explain, regen string
			}{
				{"build", "flutter-build", "Flutter/Dart compiled build artifacts.", "flutter build / flutter run"},
				{".dart_tool", "dart-tool", "Dart analyzer, package_config and build_runner cache.", "flutter pub get / dart pub get"},
				{"ios/Flutter/ephemeral", "flutter-ios-ephemeral", "Ephemeral iOS Flutter build configuration.", "flutter build ios / flutter run"},
				{"macos/Flutter/ephemeral", "flutter-macos-ephemeral", "Ephemeral macOS Flutter build configuration.", "flutter build macos / flutter run"},
				{"linux/flutter/ephemeral", "flutter-linux-ephemeral", "Ephemeral Linux Flutter build configuration.", "flutter build linux / flutter run"},
				{"windows/flutter/ephemeral", "flutter-windows-ephemeral", "Ephemeral Windows Flutter build configuration.", "flutter build windows / flutter run"},
			} {
				dir := filepath.Join(p.Path, filepath.FromSlash(art.rel))
				if !isDir(dir) {
					continue
				}
				it, ok := build(env, spec{
					source: "flutter", category: item.Flutter, kind: art.kind,
					name: p.Name + " · " + art.rel, path: dir,
					explain: art.explain, regen: art.regen,
				})
				if !ok {
					continue
				}
				if env.Workspace.IsGitTracked(ctx, p.Path, dir) {
					it.Add("git_tracked", item.Protected, "Git could not confirm this folder is untracked")
				}
				if art.kind == "flutter-build" {
					for _, rel := range []string{"ios/ipa", "ios/archive", "ios/iphoneos", "ios/Release-iphoneos", "macos/archive", "macos/Build/Products", "app/outputs/bundle", "app/outputs/flutter-apk", "app/outputs/apk", "app/outputs/mapping", "web", "windows", "linux"} {
						_, err := os.Lstat(filepath.Join(dir, rel))
						if os.IsNotExist(err) {
							continue
						}
						if err != nil {
							it.Add("unverified_output", item.Protected, "could not inspect "+rel)
							break
						}
						it.Evidence = append(it.Evidence, "export:"+rel)
						it.Add("release_output", item.Review, "may contain an exported app, archive or release symbols in "+rel)
						break
					}
				}
				if len(projProcs) > 0 {
					it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(projProcs, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	pubCache := env.Getenv("PUB_CACHE")
	if pubCache == "" {
		if env.OS == "windows" {
			pubCache = filepath.Join(userCacheDir(env, "Pub"), "Cache")
		} else {
			pubCache = filepath.Join(env.Home, ".pub-cache")
		}
	}
	if isDir(pubCache) {
		s := spec{
			source: "flutter", category: item.Flutter, kind: "pub-cache", name: "Dart & Flutter pub cache", path: pubCache,
			level:   item.Review,
			explain: "Downloaded Dart and Flutter packages shared by every project.",
			regen:   "flutter pub get / dart pub get (network)", regrows: true,
		}
		if dartBin, err := env.LookPath("dart"); err == nil {
			s.argv = []string{dartBin, "pub", "cache", "clean", "-f"}
		}
		if it, ok := build(env, s); ok {
			it.Add("shared_cache", item.Review, "shared by every Dart and Flutter project on this machine")
			if len(dartActive) > 0 {
				it.Add("dart_running", item.Live, "Dart/Flutter process is running ("+procs.FormatList(dartActive, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	fvmBase := env.Getenv("FVM_CACHE_PATH")
	if fvmBase == "" {
		fvmBase = filepath.Join(env.Home, "fvm", "versions")
	}
	fvmBin, _ := env.LookPath("fvm")
	for _, verDir := range subdirs(fvmBase) {
		ver := filepath.Base(verDir)
		s := spec{
			source: "flutter", category: item.Flutter, kind: "fvm-version", name: "FVM Flutter SDK · " + ver, path: verDir,
			level:   item.Review,
			explain: "Cached Flutter SDK version managed by FVM.",
			regen:   "fvm install " + ver + " (network)",
		}
		if fvmBin != "" {
			s.argv = []string{fvmBin, "remove", ver}
		}
		it, ok := build(env, s)
		if !ok {
			continue
		}
		if env.Workspace != nil && len(env.Workspace.FlutterVersions[ver]) > 0 {
			it.Add("used_by_projects", item.Review, "pinned in .fvmrc by "+list(env.Workspace.FlutterVersions[ver], 4))
		} else {
			it.Add("unused_fvm", item.Review, "not referenced by any scanned project's .fvmrc")
		}
		if ps := env.ProcsInside(verDir); len(ps) > 0 {
			it.Add("fvm_live", item.Live, "SDK in use by "+procs.FormatList(ps, 2))
		}
		r.Items = append(r.Items, it)
	}
	return r
}
