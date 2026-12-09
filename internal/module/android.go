package module

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Android() Module {
	return Module{ID: "android", Name: "Android & JVM", Scan: scanAndroid}
}

func androidSDK(env *Env) string {
	for _, v := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if d := env.Getenv(v); d != "" && isDir(d) {
			return d
		}
	}
	var d string
	switch env.OS {
	case "darwin":
		d = filepath.Join(env.Home, "Library", "Android", "sdk")
	case "windows":
		d = filepath.Join(env.Getenv("LOCALAPPDATA"), "Android", "Sdk")
	default:
		d = filepath.Join(env.Home, "Android", "Sdk")
	}
	if isDir(d) {
		return d
	}
	return ""
}

func sdkTool(env *Env, sdk, name string) string {
	if runtime.GOOS == "windows" {
		name += ".bat"
	}
	for _, dir := range []string{"latest", ""} {
		p := filepath.Join(sdk, "cmdline-tools", dir, "bin", name)
		if dir == "" {
			ms, _ := filepath.Glob(filepath.Join(sdk, "cmdline-tools", "*", "bin", name))
			if len(ms) == 0 {
				continue
			}
			p = ms[len(ms)-1]
		}
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if p, err := env.LookPath(name); err == nil {
		return p
	}
	return ""
}

var reGradleVersionDir = regexp.MustCompile(`^[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:-[A-Za-z0-9.]+)?$`)
var reGradleDistName = regexp.MustCompile(`^gradle-([0-9]+\.[0-9]+(?:\.[0-9]+)?)-`)

func scanAndroid(ctx context.Context, env *Env) Result {
	var r Result
	now := env.Clock()
	studio := env.IsRunning("studio", "studio64")
	emulator := env.IsRunning("qemu-system-aarch64", "qemu-system-x86_64")
	var gradleActive []procs.Proc
	if env.Procs != nil {
		gradleActive = env.Procs.MatchingArgs([]string{"java", "gradle"}, "GradleDaemon", "GradleWrapperMain", "org.gradle")
	}

	avdHome := env.Getenv("ANDROID_AVD_HOME")
	if avdHome == "" {
		avdHome = filepath.Join(env.Home, ".android", "avd")
	}
	sysImageUsers := avdSystemImageUsers(avdHome)

	if sdk := androidSDK(env); sdk != "" {
		sdkmanager := sdkTool(env, sdk, "sdkmanager")
		var usedBy map[string][]string
		if len(subdirs(filepath.Join(sdk, "ndk"))) > 0 {
			if env.Workspace != nil {
				usedBy = env.Workspace.NDKVersions
			} else {
				usedBy = ndkUsers(env)
			}
		}
		pkg := func(dir, id, name, explain string, users []string, userKind string) {
			s := spec{source: "android", category: item.Android, kind: "android-sdk-package", name: name, path: dir,
				level: item.Review, explain: explain, regen: "Android Studio › SDK Manager, or sdkmanager \"" + id + "\" (network)"}
			if sdkmanager != "" {
				s.argv = []string{sdkmanager, "--uninstall", id}
			}
			it, ok := build(env, s)
			if !ok {
				return
			}
			if sdkmanager == "" {
				it.Action = item.Action{Kind: item.Manual, How: "Android Studio › Settings › Languages & Frameworks › Android SDK (or install the SDK command-line tools for sdkmanager)"}
				it.Add("no_sdkmanager", item.Protected, "the SDK's command-line tools are not installed, so there is no sdkmanager to remove it with")
			}
			switch {
			case len(users) > 0:
				it.Add("used_by_projects", item.Review, "used by "+strings.Join(users, ", ")+"; their next Android build downloads it again")
			case userKind == "avd":
				it.Add("unused_sysimage", item.Review, "no local AVD emulator references this system image")
			case usedBy != nil && userKind == "ndk":
				it.Add("pinned", item.Review, "no scanned project names this version, but the Android Gradle plugin may use it as its default; Gradle downloads it again if so")
			default:
				it.Add("pinned", item.Review, "a project may pin this version (ndkVersion, compileSdk); Gradle downloads it again if so")
			}
			if studio {
				it.Add("studio_running", item.Live, "Android Studio is running; quit it before changing the SDK")
			}
			r.Items = append(r.Items, it)
		}
		for _, d := range subdirs(filepath.Join(sdk, "ndk")) {
			v := filepath.Base(d)
			pkg(d, "ndk;"+v, "NDK "+v, "Native development kit for C/C++ code in Android apps.", usedBy[v], "ndk")
		}
		for _, api := range subdirs(filepath.Join(sdk, "system-images")) {
			for _, tag := range subdirs(api) {
				for _, abi := range subdirs(tag) {
					id := strings.Join([]string{"system-images", filepath.Base(api), filepath.Base(tag), filepath.Base(abi)}, ";")
					rel := filepath.ToSlash(filepath.Join("system-images", filepath.Base(api), filepath.Base(tag), filepath.Base(abi)))
					pkg(abi, id, "System image "+filepath.Base(api)+" "+filepath.Base(tag)+" "+filepath.Base(abi),
						"The Android OS image emulators boot from.", sysImageUsers[rel], "avd")
				}
			}
		}
		avdmanager := sdkTool(env, sdk, "avdmanager")
		for _, d := range subdirs(avdHome) {
			name, ok := strings.CutSuffix(filepath.Base(d), ".avd")
			if !ok {
				continue
			}
			s := spec{source: "android", category: item.Android, kind: "android-avd", name: "Emulator · " + name, path: d,
				level: item.Review, explain: "An Android emulator: its disk, installed apps and data.",
				regen: "Android Studio › Device Manager › Create device"}
			if avdmanager != "" {
				s.argv = []string{avdmanager, "delete", "avd", "-n", name}
			}
			it, ok := build(env, s)
			if !ok {
				continue
			}
			if avdmanager == "" {
				it.Action = item.Action{Kind: item.Manual, How: "Android Studio › Device Manager › ⋮ › Delete"}
				it.Add("no_avdmanager", item.Protected, "the SDK's command-line tools are not installed, so there is no avdmanager to remove it with")
			}
			it.Add("app_data", item.Review, "deletes the apps and data inside this emulator")
			if emulator {
				it.Add("emulator_running", item.Live, "an emulator is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// Unified Gradle caches & wrapper distributions (per-version smart usage, zero double-counting)
	gradle := env.Getenv("GRADLE_USER_HOME")
	if gradle == "" {
		gradle = filepath.Join(env.Home, ".gradle")
	}
	var gradleUsers map[string][]string
	if env.Workspace != nil {
		gradleUsers = env.Workspace.GradleVersions
	}
	if cachesDir := filepath.Join(gradle, "caches"); isDir(cachesDir) {
		for _, sub := range subdirs(cachesDir) {
			base := filepath.Base(sub)
			var it item.Item
			var ok bool
			switch {
			case reGradleVersionDir.MatchString(base):
				users := gradleUsers[base]
				lvl := item.Safe
				if len(users) > 0 {
					lvl = item.Review
				}
				it, ok = build(env, spec{
					source: "android", category: item.Android, kind: "gradle-version-cache",
					name: "Gradle " + base + " cache", path: sub, level: lvl,
					explain: "Version-specific Gradle script, DSL and task cache.",
					regen:   "Gradle rebuilds it on next build using Gradle " + base, regrows: true,
				})
				if ok {
					if len(users) > 0 {
						it.Add("used_by_projects", item.Review, "used by "+list(users, 4))
					} else if env.Workspace != nil {
						it.Note = joinNote(it.Note, "not referenced by any scanned project's gradle-wrapper.properties")
					}
				}
			case base == "modules-2":
				it, ok = build(env, spec{
					source: "android", category: item.Android, kind: "gradle-modules",
					name: "Gradle dependency cache", path: sub, level: item.Review,
					explain: "Downloaded Maven/Gradle JARs and AARs shared across projects.",
					regen:   "Gradle re-downloads dependencies on next build (network)", regrows: true,
				})
				if ok {
					it.Add("shared_cache", item.Review, "shared by every Gradle project on this machine")
				}
			case base == "build-cache-1":
				it, ok = build(env, spec{
					source: "android", category: item.Android, kind: "gradle-build-cache",
					name: "Gradle build cache", path: sub, level: item.Safe,
					explain: "Reusable task outputs cached across Gradle builds.",
					regen:   "Gradle repopulates it as you build", regrows: true,
				})
			case strings.HasPrefix(base, "transforms-"):
				it, ok = build(env, spec{
					source: "android", category: item.Android, kind: "gradle-transforms",
					name: "Gradle artifact transforms (" + base + ")", path: sub, level: item.Safe,
					explain: "Transformed AAR/JAR artifacts cached by Gradle.",
					regen:   "Gradle re-transforms artifacts on next build", regrows: true,
				})
			default:
				continue
			}
			if !ok {
				continue
			}
			if len(gradleActive) > 0 {
				it.Add("gradle_running", item.Live, "Gradle daemon is running ("+procs.FormatList(gradleActive, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if distsDir := filepath.Join(gradle, "wrapper", "dists"); isDir(distsDir) {
		for _, sub := range subdirs(distsDir) {
			base := filepath.Base(sub)
			ver := ""
			if m := reGradleDistName.FindStringSubmatch(base); m != nil {
				ver = m[1]
			}
			users := gradleUsers[ver]
			lvl := item.Safe
			if len(users) > 0 || ver == "" {
				lvl = item.Review
			}
			it, ok := build(env, spec{
				source: "android", category: item.Android, kind: "gradle-wrapper-dist",
				name: "Gradle wrapper · " + strings.TrimPrefix(base, "gradle-"), path: sub, level: lvl,
				explain: "Downloaded Gradle distribution unpacked by project gradlew wrappers.",
				regen:   "gradlew downloads it again on next build (network)",
			})
			if !ok {
				continue
			}
			if len(users) > 0 {
				it.Add("used_by_projects", item.Review, "used by "+list(users, 4))
			} else if ver != "" && env.Workspace != nil {
				it.Note = joinNote(it.Note, "not referenced by any scanned project's gradle-wrapper.properties")
			}
			if len(gradleActive) > 0 {
				it.Add("gradle_running", item.Live, "Gradle daemon is running ("+procs.FormatList(gradleActive, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if jdks := filepath.Join(gradle, "jdks"); isDir(jdks) {
		if it, ok := build(env, spec{
			source: "android", category: item.Android, kind: "gradle-jdks",
			name: "Gradle JDK toolchains", path: jdks, level: item.Review,
			explain: "JDKs auto-provisioned by Gradle toolchain resolvers.",
			regen:   "Gradle downloads required JDKs on next build (network)",
		}); ok {
			it.Add("shared_cache", item.Review, "shared by Gradle projects using Java toolchains")
			if len(gradleActive) > 0 {
				it.Add("gradle_running", item.Live, "Gradle daemon is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// Maven, Ivy, Coursier global caches
	m2Repo := filepath.Join(env.Home, ".m2", "repository")
	if isDir(m2Repo) {
		if it, ok := build(env, spec{
			source: "android", category: item.Android, kind: "maven-repo",
			name: "Maven local repository", path: m2Repo, level: item.Review,
			explain: "Downloaded JARs, POMs and locally installed artifacts in ~/.m2/repository.",
			regen:   "mvn dependency:resolve / mvn build (network)", regrows: true,
		}); ok {
			it.Add("shared_cache", item.Review, "shared across all Maven and Gradle-mavenLocal projects")
			if ps := env.AnyRunning("mvn", "mvnw"); len(ps) > 0 {
				it.Add("maven_running", item.Live, "Maven is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if ivy := filepath.Join(env.Home, ".ivy2", "cache"); isDir(ivy) {
		if it, ok := build(env, spec{
			source: "android", category: item.Android, kind: "ivy-cache",
			name: "Ivy / sbt dependency cache", path: ivy, level: item.Review,
			explain: "Cached JVM artifacts downloaded by Ivy and sbt.",
			regen:   "sbt update (network)", regrows: true,
		}); ok {
			if ps := env.AnyRunning("sbt"); len(ps) > 0 {
				it.Add("sbt_running", item.Live, "sbt is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	coursierDir := userCacheDir(env, "Coursier")
	if env.OS == "linux" {
		if !isDir(coursierDir) {
			coursierDir = userCacheDir(env, "coursier")
		}
	}
	if isDir(coursierDir) {
		if it, ok := build(env, spec{
			source: "android", category: item.Android, kind: "coursier-cache",
			name: "Coursier cache", path: coursierDir, level: item.Safe,
			explain: "Downloaded Scala/JVM artifacts cached by Coursier and sbt.",
			regen:   "sbt / cs fetch (network)", regrows: true,
		}); ok {
			if ps := env.AnyRunning("sbt", "cs", "scala"); len(ps) > 0 {
				it.Add("scala_running", item.Live, "Scala/sbt process is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// Standalone JVM project build outputs (Gradle/Maven/sbt)
	if env.Workspace != nil {
		for _, p := range env.Workspace.Projects {
			projProcs := env.ProcsInside(p.Path)
			if p.HasEco(workspace.EcoGradle) && !p.HasEco(workspace.EcoFlutter) && !p.HasEco(workspace.EcoNode) {
				for _, rel := range []string{"build", ".gradle", "app/build"} {
					dir := filepath.Join(p.Path, filepath.FromSlash(rel))
					if !isDir(dir) {
						continue
					}
					if p.InGit && env.Workspace.IsGitTracked(ctx, p.GitRoot, dir) {
						continue
					}
					it, ok := build(env, spec{
						source: "android", category: item.Android, kind: "gradle-project-build",
						name: p.Name + " · " + rel, path: dir,
						explain: "Gradle project build output and local task cache.",
						regen:   "./gradlew build",
					})
					if !ok {
						continue
					}
					if rel != ".gradle" && p.ActiveWithin(7*24*time.Hour, now) {
						it.Add("recent_project", item.Review, "project changed in the last 7 days")
					}
					if len(projProcs) > 0 {
						it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(projProcs, 2)+")")
					}
					r.Items = append(r.Items, it)
				}
			}
			if (p.HasEco(workspace.EcoMaven) || p.HasEco(workspace.EcoSbt)) && !p.HasEco(workspace.EcoRust) {
				target := filepath.Join(p.Path, "target")
				if isDir(target) && (!p.InGit || !env.Workspace.IsGitTracked(ctx, p.GitRoot, target)) {
					toolName := "mvn compile"
					if p.HasEco(workspace.EcoSbt) {
						toolName = "sbt compile"
					}
					it, ok := build(env, spec{
						source: "android", category: item.Android, kind: "jvm-target",
						name: p.Name + " · target", path: target,
						explain: "Compiled classes and packaged JARs/WARs.",
						regen:   toolName,
					})
					if ok {
						if p.ActiveWithin(7*24*time.Hour, now) {
							it.Add("recent_project", item.Review, "project changed in the last 7 days")
						}
						if len(projProcs) > 0 {
							it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(projProcs, 2)+")")
						}
						r.Items = append(r.Items, it)
					}
				}
			}
		}
	}
	return r
}

func avdSystemImageUsers(avdHome string) map[string][]string {
	out := map[string][]string{}
	for _, d := range subdirs(avdHome) {
		avdName, ok := strings.CutSuffix(filepath.Base(d), ".avd")
		if !ok {
			continue
		}
		b, err := os.ReadFile(filepath.Join(d, "config.ini"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok && strings.TrimSpace(k) == "image.sysdir.1" {
				rel := strings.Trim(filepath.ToSlash(strings.TrimSpace(v)), "/")
				if rel != "" && !slices.Contains(out[rel], avdName) {
					out[rel] = append(out[rel], avdName)
				}
			}
		}
	}
	return out
}
