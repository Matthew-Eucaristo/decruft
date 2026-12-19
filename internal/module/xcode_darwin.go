package module

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/format"
	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

// Xcode: DerivedData and DeviceSupport folders (Xcode recreates both; Apple's
// Storage settings remove them the same way, as folders), Archives (shown,
// removed only in Xcode's Organizer), and simulators through `xcrun simctl`.
func Xcode() Module {
	return Module{ID: "xcode", Name: "Xcode & Simulators", Scan: scanXcode}
}

func scanXcode(ctx context.Context, env *Env) Result {
	var r Result
	dev := filepath.Join(env.Home, "Library", "Developer")
	xcodeRunning := env.IsRunning("Xcode", "xcodebuild", "swift-frontend", "swift-build", "swiftc", "clang", "clang++", "XCBBuildService")
	live := func(it *item.Item) {
		if xcodeRunning {
			it.Add("xcode_running", item.Live, "Xcode is running; quit it first so it does not write here mid-move")
		}
	}

	derived := filepath.Join(dev, "Xcode", "DerivedData")
	var projects []item.Item
	where := map[string]string{} // item ID → the project's folder, to tell same-named projects apart
	for _, d := range subdirs(derived) {
		base := filepath.Base(d)
		name, explain, shared := base, "Build products, indexes and logs for one project. Xcode rebuilds them.", false
		if s, ok := derivedShared[base]; ok {
			name, explain, shared = s[0], s[1], true
		} else if i := strings.LastIndexByte(base, '-'); i > 0 && len(base)-i > 20 {
			name = base[:i] // Project-abcdefghijklmnopqrstuvwxyz
		}
		it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "xcode-derived-data", name: "DerivedData · " + name, path: d,
			explain: explain, regen: "the next build in Xcode (slower once, re-indexes)", regrows: shared, sharedCompilerCache: shared,
		})
		if !ok {
			continue
		}
		if fi, err := os.Stat(d); err == nil {
			it.Note = "last written " + fi.ModTime().Format("2006-01-02")
		}
		if ws, opened := derivedInfo(d); ws != "" {
			where[it.ID] = projectLabel(ws)
			if !opened.IsZero() {
				it.Note = "last opened " + opened.Local().Format("2006-01-02")
			}
			if projectGone(ws, env.Home) {
				it.Note = joinNote(it.Note, "its project "+format.Tilde(ws, env.Home)+" no longer exists")
			}
		}
		protectSwiftCheckouts(&it, filepath.Join(d, "SourcePackages"))
		if shared && it.Level == item.Safe {
			checkCompilerCache(&it)
		}
		live(&it)
		projects = append(projects, it)
	}
	named := map[string]int{}
	for _, it := range projects {
		named[it.Name]++
	}
	for i := range projects {
		if w := where[projects[i].ID]; named[projects[i].Name] > 1 && w != "" {
			projects[i].Name += " (" + w + ")"
		}
	}
	for i := range projects {
		project := &projects[i]
		selected := env.CheckPath == "" || env.CheckPath == project.Path || strings.HasPrefix(env.CheckPath, project.Path+string(filepath.Separator))
		if selected && where[project.ID] != "" && !project.Regrows && project.Level == item.Review {
			r.Items = append(r.Items, projectModuleCaches(env, project)...)
		}
		r.Items = append(r.Items, *project)
	}

	for _, plat := range []string{"iOS", "watchOS", "tvOS", "visionOS", "macOS"} {
		dir := filepath.Join(dev, "Xcode", plat+" DeviceSupport")
		for _, d := range subdirs(dir) {
			it, ok := build(env, spec{
				source: "xcode", category: item.Xcode, kind: "xcode-device-support",
				name: plat + " DeviceSupport · " + filepath.Base(d), path: d, level: item.Review,
				explain: "Debug symbols Xcode copied from a device running this OS version.",
				regen:   "Xcode copies them again the next time such a device connects (takes minutes)",
			})
			if !ok {
				continue
			}
			it.Add("device_symbols", item.Review, "keep the versions your devices still run")
			live(&it)
			r.Items = append(r.Items, it)
		}
	}

	archives := filepath.Join(dev, "Xcode", "Archives")
	if isDir(archives) {
		if it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "xcode-archives", name: "Archives", path: archives,
			level:   item.Protected,
			explain: "Signed builds you archived, with the dSYMs needed to read their crash reports.",
		}); ok {
			it.Action = item.Action{Kind: item.Manual, How: "Xcode › Window › Organizer › Archives: delete the ones you will never re-submit or symbolicate"}
			it.Add("archives", item.Protected, "holds dSYMs for crash symbolication; remove them in Xcode's Organizer")
			r.Items = append(r.Items, it)
		}
	}

	if pre := filepath.Join(dev, "Xcode", "UserData", "Previews", "Simulator Devices"); isDir(pre) {
		if it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "xcode-previews", name: "Xcode SwiftUI Previews cache", path: pre,
			explain: "Simulator data created by SwiftUI Canvas previews.",
			regen:   "recreated automatically when opening a SwiftUI preview", regrows: true,
		}); ok {
			live(&it)
			r.Items = append(r.Items, it)
		}
	}

	if simCaches := filepath.Join(dev, "CoreSimulator", "Caches"); isDir(simCaches) {
		if it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "coresimulator-caches", name: "CoreSimulator dyld caches", path: simCaches,
			explain: "Shared dyld caches generated for iOS/watchOS/tvOS simulators.",
			regen:   "rebuilt when booting a simulator", regrows: true,
		}); ok {
			if env.IsRunning("Simulator") {
				it.Add("simulator_running", item.Live, "Simulator is running")
			}
			live(&it)
			r.Items = append(r.Items, it)
		}
	}

	for _, spm := range []string{
		filepath.Join(env.Home, "Library", "Caches", "org.swift.swiftpm"),
		filepath.Join(env.Home, "Library", "org.swift.swiftpm"),
	} {
		if !isDir(spm) {
			continue
		}
		if it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "swiftpm-cache", name: "Swift Package Manager cache", path: spm,
			level:   item.Review,
			explain: "Downloaded Swift packages and repository mirrors shared across Xcode and SwiftPM projects.",
			regen:   "swift package resolve / Xcode package resolution (network)", regrows: true,
		}); ok {
			it.Add("shared_cache", item.Review, "shared by every Swift and Xcode project on this machine")
			live(&it)
			r.Items = append(r.Items, it)
		}
		break
	}

	if pod, err := env.LookPath("pod"); err == nil {
		dir := env.Getenv("CP_CACHE_DIR")
		if dir == "" {
			dir = filepath.Join(env.Home, "Library", "Caches", "CocoaPods")
		}
		if it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "cocoapods-cache", name: "CocoaPods cache", path: dir,
			argv:    []string{pod, "cache", "clean", "--all"},
			explain: "Downloaded pod sources CocoaPods copies into projects.",
			regen:   "pod install (network)", regrows: true,
		}); ok {
			if ps := env.AnyRunning("pod"); len(ps) > 0 {
				it.Add("pod_running", item.Live, "CocoaPods is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if carthage := filepath.Join(env.Home, "Library", "Caches", "org.carthage.CarthageKit"); isDir(carthage) {
		if it, ok := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "carthage-cache", name: "Carthage cache", path: carthage,
			explain: "Cached Carthage dependency checkouts and binaries.",
			regen:   "carthage bootstrap (network)",
		}); ok {
			r.Items = append(r.Items, it)
		}
	}

	if env.Workspace != nil {
		now := env.Clock()
		for _, p := range env.Workspace.Projects {
			if !p.HasEco(workspace.EcoSwift) {
				continue
			}
			buildDir := filepath.Join(p.Path, ".build")
			if !isDir(buildDir) {
				continue
			}
			it, ok := build(env, spec{
				source: "xcode", category: item.Xcode, kind: "swiftpm-build",
				name: p.Name + " · .build", path: buildDir,
				explain: "Swift Package Manager build artifacts and checkout cache.",
				regen:   "swift build",
			})
			if !ok {
				continue
			}
			protectSwiftCheckouts(&it, buildDir)
			if p.ActiveWithin(7*24*time.Hour, now) {
				it.Add("recent_project", item.Review, "project changed in the last 7 days")
			}
			if ps := env.ProcsInside(p.Path); len(ps) > 0 {
				it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if env.CheckKind != "" && !strings.HasPrefix(env.CheckKind, "simctl-") {
		return r
	}
	xcrun, err := env.LookPath("xcrun")
	if err != nil {
		return r
	}
	if _, err := env.Output(ctx, nil, xcrun, "--find", "simctl"); err != nil {
		return r // Command Line Tools only: no simulators
	}
	sims, warn := scanSimulators(ctx, env, xcrun)
	r.Items = append(r.Items, sims...)
	r.Warnings = append(r.Warnings, warn...)
	return r
}

var moduleFile = regexp.MustCompile(`^[A-Za-z0-9_]+-[0-9A-Z]{10,32}\.(pcm|swiftmodule|d|dia|scan)$`)

func projectModuleCaches(env *Env, project *item.Item) []item.Item {
	buildDir := filepath.Join(project.Path, "Build")
	root := filepath.Join(buildDir, "Intermediates.noindex")
	if !isDir(buildDir) || !isDir(root) {
		return nil
	}
	roots := []string{root}
	archives := filepath.Join(root, "ArchiveIntermediates")
	if isDir(archives) {
		for _, scheme := range subdirs(archives) {
			if d := filepath.Join(scheme, "IntermediateBuildFilesPath"); isDir(d) {
				roots = append(roots, d)
			}
		}
	}
	var caches []item.Item
	for _, dir := range roots {
		for _, base := range []string{"ExplicitPrecompiledModules", "SwiftExplicitPrecompiledModules"} {
			path := filepath.Join(dir, base)
			if !isDir(path) {
				continue
			}
			if env.CheckPath != "" && env.CheckPath != project.Path && env.CheckPath != path {
				continue
			}
			label := "Clang modules"
			if base == "SwiftExplicitPrecompiledModules" {
				label = "Swift modules"
			}
			if dir != root {
				label += " (archive " + filepath.Base(filepath.Dir(dir)) + ")"
			}
			it, ok := buildProjectModules(env, project, path, label)
			if !ok {
				continue
			}
			caches = append(caches, it)
		}
	}
	return separateCaches(project, caches, "Keep project products, symbols and logs. Inspect them in Xcode.")
}

func buildProjectModules(env *Env, project *item.Item, path, label string) (item.Item, bool) {
	it, ok := build(env, spec{
		source: "xcode", category: item.Xcode, kind: "xcode-project-modules",
		name: project.Name + " · " + label, path: path, level: item.Review, regrows: true,
		explain: "Precompiled modules for this project. Keeps build products, debug symbols and project logs.",
		regen:   "the next Xcode build recompiles modules",
	}, identity(project.Path))
	if !ok {
		return it, false
	}
	if !recognizedModules(path) {
		it.Add("unexpected_content", item.Protected, "Could not verify the module files or found an unexpected entry.")
	} else {
		it.Add("project_modules", item.Review, "Rebuildable, but the next build will be slower. Clang caches also contain compiler diagnostics.")
	}
	return it, true
}

func recognizedModules(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) < 2 {
		return false
	}
	swift := filepath.Base(path) == "SwiftExplicitPrecompiledModules"
	files := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() {
			return false
		}
		name := e.Name()
		if name != "modules.timestamp" && !moduleFile.MatchString(name) {
			return false
		}
		files[name] = true
	}
	if !files["modules.timestamp"] {
		return false
	}
	for name := range files {
		if name == "modules.timestamp" {
			continue
		}
		ext := filepath.Ext(name)
		if swift {
			if ext != ".pcm" && ext != ".swiftmodule" {
				return false
			}
			continue
		}
		if ext == ".swiftmodule" {
			return false
		}
		stem := strings.TrimSuffix(name, ext)
		if !files[stem+".pcm"] || !files[stem+".d"] || !files[stem+".scan"] || !files[stem+".dia"] {
			return false
		}
	}
	return true
}

func protectSwiftCheckouts(it *item.Item, root string) {
	if _, err := os.Lstat(filepath.Join(root, "checkouts")); !os.IsNotExist(err) {
		it.Add("package_checkouts", item.Protected, "Swift package checkouts may contain local edits. Inspect them before cleaning.")
	}
}

func checkCompilerCache(it *item.Item) {
	base := filepath.Base(it.Path)
	err := filepath.WalkDir(it.Path, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type().IsRegular() {
			name := entry.Name()
			switch base {
			case "ModuleCache.noindex", "SDKExplicitPrecompiledModules":
				if name == "modules.timestamp" || name == "Session.modulevalidation" || strings.HasSuffix(name, ".pcm") || strings.HasSuffix(name, ".swiftmodule") {
					return nil
				}
			case "SDKStatCaches.noindex":
				if strings.HasSuffix(name, ".sdkstatcache") {
					return nil
				}
			case "CompilationCache.noindex":
				switch strings.TrimSuffix(name, ".shared") {
				case "index.v1", "data.v1", "actions.v1", "lock":
					return nil
				}
			}
		}
		it.Add("unexpected_content", item.Review, "This shared compiler cache contains an unrecognized file or link.")
		return fs.SkipAll
	})
	if err != nil {
		it.Add("incomplete_scan", item.Protected, "Could not verify compiler cache contents.")
	}
}

// derivedShared are DerivedData's folders that every project shares.
var derivedShared = map[string][2]string{
	"ModuleCache.noindex":           {"Module cache", "Precompiled Clang and Swift modules shared by every project."},
	"SDKExplicitPrecompiledModules": {"SDK explicit modules", "SDK modules Xcode precompiles for explicitly built modules, shared by every project."},
	"SDKStatCaches.noindex":         {"SDK stat caches", "Cached file lookups in the SDKs that speed up every build."},
	"CompilationCache.noindex":      {"Compilation cache", "Compiler outputs Xcode reuses across builds and projects."},
}

// derivedInfo reads the info.plist Xcode keeps in a project's DerivedData
// folder: the workspace it builds and when Xcode last opened it.
func derivedInfo(dir string) (workspace string, opened time.Time) {
	b, err := os.ReadFile(filepath.Join(dir, "info.plist"))
	if err != nil {
		return "", time.Time{}
	}
	var doc struct {
		Dict struct {
			Entries []struct {
				XMLName xml.Name
				Text    string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if xml.Unmarshal(b, &doc) != nil {
		return "", time.Time{}
	}
	e := doc.Dict.Entries
	for i := 0; i+1 < len(e); i++ {
		if e[i].XMLName.Local != "key" {
			continue
		}
		switch v := e[i+1]; {
		case e[i].Text == "WorkspacePath" && v.XMLName.Local == "string" && filepath.IsAbs(v.Text):
			workspace = filepath.Clean(v.Text)
		case e[i].Text == "LastAccessedDate" && v.XMLName.Local == "date":
			opened, _ = time.Parse(time.RFC3339, v.Text)
		}
	}
	return workspace, opened
}

// projectGone reports a workspace that is certainly deleted. Paths on other
// volumes (an unplugged drive) and in the folders macOS asks permission for
// (Desktop, Documents, Downloads, iCloud Drive, cloud storage) are not checked: they would
// look missing or trigger a privacy prompt the scan did not ask for.
func projectGone(ws, home string) bool {
	if strings.HasPrefix(ws, "/Volumes/") {
		return false
	}
	for _, d := range []string{"Desktop", "Documents", "Downloads", filepath.Join("Library", "Mobile Documents"), filepath.Join("Library", "CloudStorage")} {
		if strings.HasPrefix(ws, filepath.Join(home, d)+string(filepath.Separator)) {
			return false
		}
	}
	_, err := os.Stat(ws)
	return errors.Is(err, fs.ErrNotExist)
}

// projectLabel names the folder a workspace lives in by its last two parts:
// ~/dev/shop/ios/Runner.xcworkspace → shop/ios.
func projectLabel(ws string) string {
	dir := ws
	if ext := filepath.Ext(ws); ext == ".xcworkspace" || ext == ".xcodeproj" {
		dir = filepath.Dir(ws)
	}
	parent := filepath.Base(filepath.Dir(dir))
	if parent == "/" || parent == "." {
		return filepath.Base(dir)
	}
	return parent + "/" + filepath.Base(dir)
}

type simDevice struct {
	UDID         string `json:"udid"`
	Name         string `json:"name"`
	State        string `json:"state"`
	IsAvailable  bool   `json:"isAvailable"`
	DataPath     string `json:"dataPath"`
	DataPathSize int64  `json:"dataPathSize"`
	LastUsedAt   string `json:"lastUsedAt"`
	Availability string `json:"availabilityError"`
}

type simRuntime struct {
	Identifier        string `json:"identifier"`
	RuntimeIdentifier string `json:"runtimeIdentifier"`
	Platform          string `json:"platformIdentifier"`
	Version           string `json:"version"`
	Build             string `json:"build"`
	Deletable         bool   `json:"deletable"`
	SizeBytes         int64  `json:"sizeBytes"`
	State             string `json:"state"`
	LastUsedAt        string `json:"lastUsedAt"`
	Kind              string `json:"kind"`
}

func scanSimulators(ctx context.Context, env *Env, xcrun string) ([]item.Item, []string) {
	var items []item.Item
	var warns []string
	out, err := env.Output(ctx, nil, xcrun, "simctl", "list", "devices", "-j")
	if err != nil {
		return nil, []string{"simctl list devices: " + err.Error()}
	}
	var dl struct {
		Devices map[string][]simDevice `json:"devices"`
	}
	if err := json.Unmarshal(out, &dl); err != nil || dl.Devices == nil {
		return nil, []string{"simctl list devices: unrecognised output; simulators skipped"}
	}
	booted := map[string]bool{} // runtime identifiers with a booted device
	var unavailable []simDevice
	runtimesOf := map[string]int{}
	keys := make([]string, 0, len(dl.Devices))
	for k := range dl.Devices {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, rt := range keys {
		for _, d := range dl.Devices[rt] {
			runtimesOf[rt]++
			if d.State == "Booted" {
				booted[rt] = true
			}
			if !d.IsAvailable {
				unavailable = append(unavailable, d)
				continue
			}
			it := simItem(env, xcrun, rt, d)
			items = append(items, it)
		}
	}
	if len(unavailable) > 0 {
		var bytes int64
		for _, d := range unavailable {
			bytes += max(d.DataPathSize, 0)
		}
		it, _ := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "simctl-unavailable",
			name:    fmt.Sprintf("Unavailable simulators (%d)", len(unavailable)),
			argv:    []string{xcrun, "simctl", "delete", "unavailable"},
			explain: "Simulator devices whose runtime is no longer installed. They cannot boot.",
		}, fmt.Sprint(len(unavailable)))
		it.Bytes, it.Frees = bytes, bytes
		for _, d := range unavailable {
			dir := filepath.Dir(d.DataPath)
			if !filepath.IsAbs(d.DataPath) || d.UDID == "" {
				it.Add("missing_device", item.Protected, "Cannot verify an unavailable simulator.")
				break
			}
			protectPath(env, &it, dir, Measured{})
			if d.State != "Shutdown" {
				it.Add("device_busy", item.Live, "An unavailable simulator is not shut down.")
			}
			it.Evidence = append(it.Evidence, d.UDID, dir, identity(dir))
		}
		items = append(items, it)
	}

	out, err = env.Output(ctx, nil, xcrun, "simctl", "runtime", "list", "-j")
	if err != nil {
		return items, append(warns, "simctl runtime list: "+err.Error())
	}
	var rts map[string]simRuntime
	if err := json.Unmarshal(out, &rts); err != nil {
		return items, append(warns, "simctl runtime list: unrecognised output; runtimes skipped")
	}
	perPlatform := map[string]int{}
	for _, rt := range rts {
		perPlatform[rt.Platform]++
	}
	ids := make([]string, 0, len(rts))
	for id := range rts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		rt := rts[id]
		plat := platformName(rt.Platform)
		it, _ := build(env, spec{
			source: "xcode", category: item.Xcode, kind: "simctl-runtime",
			name:    fmt.Sprintf("%s %s simulator runtime", plat, rt.Version),
			argv:    []string{xcrun, "simctl", "runtime", "delete", rt.Identifier},
			level:   item.Review,
			explain: fmt.Sprintf("The %s %s (%s) system image simulators boot from. macOS counts it as System Data.", plat, rt.Version, rt.Build),
			regen:   "Xcode › Settings › Components, or xcodebuild -downloadPlatform " + plat,
		}, rt.State, fmt.Sprint(rt.Deletable))
		it.Bytes, it.Frees, it.SystemData = rt.SizeBytes, rt.SizeBytes, true
		if t, err := time.Parse(time.RFC3339, rt.LastUsedAt); err == nil {
			it.Note = "last used " + t.Format("2006-01-02")
		}
		if n := runtimesOf[rt.RuntimeIdentifier]; n > 0 {
			it.Note = joinNote(it.Note, fmt.Sprintf("%d simulator device(s) use it and become unavailable", n))
		}
		if perPlatform[rt.Platform] == 1 {
			it.Add("only_runtime", item.Review, "the only "+plat+" runtime: you will need to download it again (several GB) to run "+plat+" simulators")
		} else {
			it.Add("runtime", item.Review, "large download to get back")
		}
		switch {
		case !rt.Deletable:
			it.Add("not_deletable", item.Protected, "simctl says this runtime cannot be deleted (it came with Xcode or the system)")
			it.Action = item.Action{Kind: item.Manual, How: "Xcode › Settings › Components"}
		case booted[rt.RuntimeIdentifier]:
			it.Add("booted", item.Live, "a simulator using this runtime is booted")
		}
		it.Evidence = append(it.Evidence, fmt.Sprint(booted[rt.RuntimeIdentifier]))
		items = append(items, it)
	}
	return items, warns
}

func simItem(env *Env, xcrun, runtimeID string, d simDevice) item.Item {
	dir := filepath.Dir(d.DataPath) // Devices/<udid>
	it, _ := build(env, spec{
		source: "xcode", category: item.Xcode, kind: "simctl-device",
		name:    fmt.Sprintf("Simulator · %s (%s)", d.Name, runtimeLabel(runtimeID)),
		argv:    []string{xcrun, "simctl", "delete", d.UDID},
		level:   item.Review,
		explain: "A simulator device: its installed apps, their data and settings.",
		regen:   "Xcode › Window › Devices and Simulators › +, then reinstall your app",
	}, d.State)
	if !filepath.IsAbs(d.DataPath) || d.UDID == "" {
		it.Add("missing_device", item.Protected, "Cannot verify this simulator.")
		return it
	}
	it.Path = dir
	it.Bytes, it.Frees = max(d.DataPathSize, 0), -1
	m := env.Measure(dir)
	protectPath(env, &it, dir, m)
	if !m.Missing {
		it.Bytes, it.Frees = m.Bytes, m.Frees
	}
	if t, err := time.Parse(time.RFC3339, d.LastUsedAt); err == nil {
		it.Note = "last used " + t.Format("2006-01-02")
	}
	it.Add("app_data", item.Review, "deletes the apps and data inside this simulator")
	if d.State != "Shutdown" {
		it.Add("booted", item.Live, "this simulator is "+strings.ToLower(d.State))
	}
	it.Evidence = append(it.Evidence, identity(dir))
	return it
}

func platformName(id string) string {
	switch {
	case strings.Contains(id, "iphone"):
		return "iOS"
	case strings.Contains(id, "watch"):
		return "watchOS"
	case strings.Contains(id, "appletv"):
		return "tvOS"
	case strings.Contains(id, "xr"):
		return "visionOS"
	}
	return id
}

// runtimeLabel turns com.apple.CoreSimulator.SimRuntime.iOS-27-0 into iOS 27.0.
func runtimeLabel(id string) string {
	s := id[strings.LastIndexByte(id, '.')+1:]
	if i := strings.IndexByte(s, '-'); i > 0 {
		return s[:i] + " " + strings.ReplaceAll(s[i+1:], "-", ".")
	}
	return s
}
