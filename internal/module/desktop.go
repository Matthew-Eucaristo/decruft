package module

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
)

// Desktop scans pure browser caches, Android Studio caches, Electron/desktop
// app caches, auto-updater staging caches, macOS diagnostic/app logs, safe
// Apple caches and orphaned macOS saved application states.
func Desktop() Module {
	return Module{ID: "desktop", Name: "Desktop & Browsers", Scan: scanDesktop}
}

func scanDesktop(_ context.Context, env *Env) Result {
	var r Result
	r.Items = append(r.Items, scanBrowserAppCaches(env)...)
	r.Items = append(r.Items, scanAndroidStudioCaches(env)...)
	r.Items = append(r.Items, scanDesktopAppCaches(env)...)
	r.Items = append(r.Items, scanUpdaterCaches(env)...)
	if env.OS == "darwin" {
		r.Items = append(r.Items, scanMacOSLogs(env)...)
		r.Items = append(r.Items, scanMacOSAppleCaches(env)...)
		if env.CheckKind == "" || env.CheckKind == "orphaned-saved-state" {
			r.Items = append(r.Items, scanOrphanedSavedState(env)...)
		}
	}
	return r
}

type browserCacheTarget struct {
	dir   string
	app   string
	name  string
	procs []string
}

func scanBrowserAppCaches(env *Env) []item.Item {
	var targets []browserCacheTarget
	switch env.OS {
	case "darwin":
		caches := filepath.Join(env.Home, "Library", "Caches")
		targets = append(targets,
			browserCacheTarget{filepath.Join(caches, "Google", "Chrome"), "Chrome", "Chrome browser cache", []string{"Google Chrome", "chrome"}},
			browserCacheTarget{filepath.Join(caches, "Google", "Chrome-headless"), "Chrome", "Chrome Headless cache", []string{"Google Chrome", "chrome", "chrome-headless-shell"}},
			browserCacheTarget{filepath.Join(caches, "BraveSoftware", "Brave-Browser"), "Brave", "Brave browser cache", []string{"Brave Browser", "brave"}},
			browserCacheTarget{filepath.Join(caches, "company.thebrowser.Browser"), "Arc", "Arc browser cache", []string{"Arc"}},
			browserCacheTarget{filepath.Join(caches, "Microsoft Edge"), "Microsoft Edge", "Microsoft Edge browser cache", []string{"Microsoft Edge", "msedge"}},
		)
		if matches, _ := filepath.Glob(filepath.Join(caches, "Firefox", "Profiles", "*", "cache2")); len(matches) > 0 {
			sort.Strings(matches)
			for _, m := range matches {
				prof := filepath.Base(filepath.Dir(m))
				targets = append(targets, browserCacheTarget{m, "Firefox", "Firefox cache · " + prof, []string{"firefox", "firefox-bin"}})
			}
		}
	case "linux":
		targets = append(targets,
			browserCacheTarget{userCacheDir(env, "google-chrome"), "Chrome", "Chrome browser cache", []string{"chrome", "google-chrome", "google-chrome-stable"}},
			browserCacheTarget{userCacheDir(env, "chromium"), "Chromium", "Chromium browser cache", []string{"chromium", "chromium-browser"}},
			browserCacheTarget{userCacheDir(env, "BraveSoftware", "Brave-Browser"), "Brave", "Brave browser cache", []string{"brave", "brave-browser"}},
		)
		if matches, _ := filepath.Glob(userCacheDir(env, "mozilla", "firefox", "*", "cache2")); len(matches) > 0 {
			sort.Strings(matches)
			for _, m := range matches {
				prof := filepath.Base(filepath.Dir(m))
				targets = append(targets, browserCacheTarget{m, "Firefox", "Firefox cache · " + prof, []string{"firefox", "firefox-bin", "firefox-esr"}})
			}
		}
	case "windows":
		targets = append(targets,
			browserCacheTarget{userCacheDir(env, "Google", "Chrome", "User Data", "Default", "Cache"), "Chrome", "Chrome browser cache", []string{"chrome"}},
			browserCacheTarget{userCacheDir(env, "Microsoft", "Edge", "User Data", "Default", "Cache"), "Microsoft Edge", "Microsoft Edge browser cache", []string{"msedge"}},
			browserCacheTarget{userCacheDir(env, "BraveSoftware", "Brave-Browser", "User Data", "Default", "Cache"), "Brave", "Brave browser cache", []string{"brave"}},
		)
	}

	var out []item.Item
	for _, t := range targets {
		if !isDir(t.dir) {
			continue
		}
		it, ok := build(env, spec{
			source: "desktop", category: item.System, kind: "browser-cache",
			name: t.name, path: t.dir, level: item.Safe,
			explain: "HTTP, code and GPU cache for " + t.app + ". Cookies, history, passwords and extensions are never touched.",
			regen:   "recreated automatically as you browse", regrows: true,
		})
		if !ok {
			continue
		}
		if ps := env.AnyRunning(t.procs...); len(ps) > 0 {
			it.Add("browser_running", item.Live, t.app+" is running ("+procs.FormatList(ps, 2)+")")
		}
		out = append(out, it)
	}
	return out
}

func scanAndroidStudioCaches(env *Env) []item.Item {
	googleBase := userCacheDir(env, "Google")
	if !isDir(googleBase) {
		return nil
	}
	var studioDirs []string
	for _, d := range subdirs(googleBase) {
		if strings.HasPrefix(filepath.Base(d), "AndroidStudio") {
			studioDirs = append(studioDirs, d)
		}
	}
	if len(studioDirs) == 0 {
		return nil
	}
	sort.Slice(studioDirs, func(i, j int) bool {
		return compareVersionNames(filepath.Base(studioDirs[i]), filepath.Base(studioDirs[j])) < 0
	})
	latest := filepath.Base(studioDirs[len(studioDirs)-1])
	studioProcs := env.AnyRunning("studio", "studio64")

	var out []item.Item
	for _, d := range studioDirs {
		base := filepath.Base(d)
		isOld := base != latest
		lvl := item.Review
		if isOld {
			lvl = item.Safe
		}
		it, ok := build(env, spec{
			source: "desktop", category: item.Android, kind: "android-studio-cache",
			name: "Android Studio cache · " + base, path: d, level: lvl,
			explain: "Android Studio indexes, caches and bytecode analysis for " + base + ".",
			regen:   "Android Studio re-indexes automatically when opened", regrows: !isOld,
		})
		if !ok {
			continue
		}
		if isOld {
			it.Note = joinNote(it.Note, "older version superseded by "+latest)
		} else {
			it.Add("active_ide_cache", item.Review, "current Android Studio cache; deleting triggers full project re-indexing")
		}
		if len(studioProcs) > 0 {
			it.Add("studio_running", item.Live, "Android Studio is running ("+procs.FormatList(studioProcs, 2)+")")
		}
		out = append(out, it)
	}
	return out
}

func compareVersionNames(a, b string) int {
	for a != "" && b != "" {
		aDig := a[0] >= '0' && a[0] <= '9'
		bDig := b[0] >= '0' && b[0] <= '9'
		if aDig && bDig {
			ai, bi := 0, 0
			for ai < len(a) && a[ai] >= '0' && a[ai] <= '9' {
				ai++
			}
			for bi < len(b) && b[bi] >= '0' && b[bi] <= '9' {
				bi++
			}
			av, _ := strconv.Atoi(a[:ai])
			bv, _ := strconv.Atoi(b[:bi])
			if av != bv {
				if av < bv {
					return -1
				}
				return 1
			}
			a, b = a[ai:], b[bi:]
			continue
		}
		if a[0] != b[0] {
			if a[0] < b[0] {
				return -1
			}
			return 1
		}
		a, b = a[1:], b[1:]
	}
	switch {
	case a == "" && b == "":
		return 0
	case a == "":
		return -1
	default:
		return 1
	}
}

func appSupportDir(env *Env) string {
	switch env.OS {
	case "darwin":
		return filepath.Join(env.Home, "Library", "Application Support")
	case "windows":
		if d := env.Getenv("APPDATA"); d != "" {
			return d
		}
		return filepath.Join(env.Home, "AppData", "Roaming")
	default:
		if d := env.Getenv("XDG_CONFIG_HOME"); d != "" {
			return d
		}
		return filepath.Join(env.Home, ".config")
	}
}

func scanDesktopAppCaches(env *Env) []item.Item {
	base := appSupportDir(env)
	if base == "" || !isDir(base) {
		return nil
	}
	apps := []struct {
		label string
		dirs  []string
		procs []string
	}{
		{"Slack", []string{"Slack"}, []string{"Slack", "slack"}},
		{"Discord", []string{"discord", "Discord"}, []string{"Discord", "discord"}},
		{"Spotify", []string{"Spotify", "spotify"}, []string{"Spotify", "spotify"}},
		{"Zoom", []string{"zoom.us", "Zoom"}, []string{"zoom.us", "Zoom", "zoom"}},
		{"Notion", []string{"Notion", "notion"}, []string{"Notion", "notion"}},
		{"Figma", []string{"Figma", "figma-linux"}, []string{"Figma", "figma-linux", "figma"}},
		{"Linear", []string{"Linear", "linear"}, []string{"Linear", "linear"}},
		{"Microsoft Teams", []string{"Microsoft/Teams", "Microsoft Teams", "Teams", "teams-for-linux"}, []string{"MSTeams", "Microsoft Teams", "Teams", "teams", "teams-for-linux"}},
		{"Obsidian", []string{"obsidian", "Obsidian"}, []string{"Obsidian", "obsidian"}},
	}
	cacheSubs := []struct{ rel, label string }{
		{"Cache", "HTTP cache"},
		{"Code Cache", "V8 code cache"},
		{"GPUCache", "GPU shader cache"},
	}

	seen := map[string]bool{}
	var out []item.Item
	for _, app := range apps {
		var running []procs.Proc
		checkedRunning := false
		for _, relDir := range app.dirs {
			appDir := filepath.Join(base, filepath.FromSlash(relDir))
			if !isDir(appDir) {
				continue
			}
			for _, sub := range cacheSubs {
				dir := filepath.Join(appDir, sub.rel)
				if !isDir(dir) {
					continue
				}
				key := strings.ToLower(filepath.Clean(dir))
				if r, err := filepath.EvalSymlinks(dir); err == nil {
					key = strings.ToLower(r)
				}
				if seen[key] {
					continue
				}
				seen[key] = true
				it, ok := build(env, spec{
					source: "desktop", category: item.System, kind: "desktop-app-cache",
					name: app.label + " · " + sub.label, path: dir, level: item.Safe,
					explain: "Rebuildable " + sub.label + " for " + app.label + ". Login sessions and app settings stay untouched.",
					regen:   "recreated automatically by " + app.label, regrows: true,
				})
				if !ok {
					continue
				}
				if !checkedRunning {
					running = env.AnyRunning(app.procs...)
					checkedRunning = true
				}
				if len(running) > 0 {
					it.Add("app_running", item.Live, app.label+" is running ("+procs.FormatList(running, 2)+")")
				}
				out = append(out, it)
			}
		}
	}
	return out
}

func scanUpdaterCaches(env *Env) []item.Item {
	var patterns []string
	switch env.OS {
	case "darwin":
		caches := filepath.Join(env.Home, "Library", "Caches")
		patterns = []string{
			filepath.Join(caches, "*-updater"),
			filepath.Join(caches, "*.ShipIt"),
		}
	case "windows":
		patterns = []string{userCacheDir(env, "*-updater")}
	default:
		return nil
	}

	seen := map[string]bool{}
	var out []item.Item
	for _, pat := range patterns {
		matches, _ := filepath.Glob(pat)
		sort.Strings(matches)
		for _, m := range matches {
			if !isDir(m) {
				continue
			}
			key := strings.ToLower(filepath.Clean(m))
			if r, err := filepath.EvalSymlinks(m); err == nil {
				key = strings.ToLower(r)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			it, ok := build(env, spec{
				source: "desktop", category: item.System, kind: "updater-cache",
				name: "Updater cache · " + filepath.Base(m), path: m, level: item.Safe,
				explain: "Downloaded app auto-updater staging files left after updates.",
				regen:   "re-downloaded automatically on the next app update",
			})
			if ok {
				out = append(out, it)
			}
		}
	}
	return out
}

func scanMacOSLogs(env *Env) []item.Item {
	logs := filepath.Join(env.Home, "Library", "Logs")
	entries := []struct {
		dir, name, explain string
		procs              []string
	}{
		{"DiagnosticReports", "Diagnostic reports logs", "Crash and hang diagnostic reports saved by macOS.", nil},
		{"CrashReporter", "CrashReporter logs", "Historical app crash reporter logs.", nil},
		{"CoreSimulator", "CoreSimulator logs", "Simulator runtime and device log files.", nil},
		{"Homebrew", "Homebrew logs", "Build and formula logs saved by Homebrew.", nil},
		{"Google", "Google app logs", "Update and background logs saved by Google apps.", nil},
		{"Claude", "Claude app logs", "Desktop session diagnostic logs saved by the Claude app.", []string{"Claude"}},
	}

	var out []item.Item
	for _, e := range entries {
		dir := filepath.Join(logs, e.dir)
		if !isDir(dir) {
			continue
		}
		it, ok := build(env, spec{
			source: "desktop", category: item.System, kind: "macos-logs",
			name: e.name, path: dir, level: item.Safe,
			explain: e.explain, regen: "recreated automatically as new logs are written", regrows: true,
		})
		if !ok {
			continue
		}
		if len(e.procs) > 0 {
			if ps := env.AnyRunning(e.procs...); len(ps) > 0 {
				it.Add("claude_running", item.Live, "Claude is running ("+procs.FormatList(ps, 2)+")")
			}
		}
		out = append(out, it)
	}
	return out
}

func scanMacOSAppleCaches(env *Env) []item.Item {
	caches := filepath.Join(env.Home, "Library", "Caches")
	entries := []struct {
		rel      string
		category item.Category
		name     string
		explain  string
		regen    string
	}{
		{
			"com.apple.amp.itmstransporter", item.Xcode, "App Store Transporter cache",
			"Cached Java runtime and metadata downloaded by Apple's iTMSTransporter.",
			"re-downloaded on the next App Store upload",
		},
		{
			"GeoServices", item.System, "Apple Maps GeoServices cache",
			"Cached Apple Maps tiles and routing metadata.",
			"recreated automatically by Apple Maps and Location Services",
		},
	}

	var out []item.Item
	for _, e := range entries {
		dir := filepath.Join(caches, e.rel)
		if !isDir(dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "desktop", category: e.category, kind: "apple-cache",
			name: e.name, path: dir, level: item.Safe,
			explain: e.explain, regen: e.regen, regrows: true,
		}); ok {
			out = append(out, it)
		}
	}
	return out
}

func scanOrphanedSavedState(env *Env) []item.Item {
	savedDir := filepath.Join(env.Home, "Library", "Saved Application State")
	dirs := subdirs(savedDir)
	if len(dirs) == 0 {
		return nil
	}
	installed := installedBundleIDs(env)
	var out []item.Item
	for _, d := range dirs {
		bundleID, ok := strings.CutSuffix(filepath.Base(d), ".savedState")
		if !ok || bundleID == "" {
			continue
		}
		low := strings.ToLower(bundleID)
		if strings.HasPrefix(low, "com.apple.") || installed[low] {
			continue
		}
		it, ok := build(env, spec{
			source: "desktop", category: item.System, kind: "orphaned-saved-state",
			name: "Saved state · " + bundleID, path: d, level: item.Review,
			explain: "Leftover saved state from an app no longer in Applications.",
			regen:   "recreated automatically if you reinstall the app",
		})
		if !ok {
			continue
		}
		it.Add("orphaned_saved_state", item.Review, "leftover saved state from an app no longer in Applications")
		out = append(out, it)
	}
	return out
}

func installedBundleIDs(env *Env) map[string]bool {
	out := map[string]bool{}
	roots := []string{
		"/Applications",
		filepath.Join(env.Home, "Applications"),
		"/System/Applications",
	}
	scanRoot := func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if strings.HasSuffix(e.Name(), ".app") {
				if id := readBundleIdentifier(filepath.Join(p, "Contents", "Info.plist")); id != "" {
					out[strings.ToLower(id)] = true
				}
				continue
			}
			if depth == 0 && e.IsDir() {
				subEntries, err := os.ReadDir(p)
				if err != nil {
					continue
				}
				for _, se := range subEntries {
					if strings.HasSuffix(se.Name(), ".app") {
						if id := readBundleIdentifier(filepath.Join(p, se.Name(), "Contents", "Info.plist")); id != "" {
							out[strings.ToLower(id)] = true
						}
					}
				}
			}
		}
	}
	for _, root := range roots {
		scanRoot(root, 0)
	}
	return out
}

func readBundleIdentifier(plistPath string) string {
	b, err := os.ReadFile(plistPath)
	if err != nil || len(b) == 0 {
		return ""
	}
	if bytes.HasPrefix(b, []byte("bplist0")) {
		if id, ok := readBPlistString(b, "CFBundleIdentifier"); ok {
			return strings.TrimSpace(id)
		}
		return ""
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
		return ""
	}
	e := doc.Dict.Entries
	for i := 0; i+1 < len(e); i++ {
		if e[i].XMLName.Local == "key" && e[i].Text == "CFBundleIdentifier" && e[i+1].XMLName.Local == "string" {
			return strings.TrimSpace(e[i+1].Text)
		}
	}
	return ""
}

func readBPlistString(b []byte, wantKey string) (string, bool) {
	if len(b) < 40 {
		return "", false
	}
	trailer := b[len(b)-32:]
	offsetSize := int(trailer[6])
	refSize := int(trailer[7])
	if !validBPlistIntSize(offsetSize) || !validBPlistIntSize(refSize) {
		return "", false
	}
	numObjects := binary.BigEndian.Uint64(trailer[8:16])
	topObject := binary.BigEndian.Uint64(trailer[16:24])
	offsetTableOffset := binary.BigEndian.Uint64(trailer[24:32])
	bodyEnd := uint64(len(b) - 32)
	if offsetTableOffset >= bodyEnd || numObjects == 0 || topObject >= numObjects {
		return "", false
	}
	if (bodyEnd-offsetTableOffset)/uint64(offsetSize) < numObjects {
		return "", false
	}

	readUint := func(s []byte) uint64 {
		var v uint64
		for _, c := range s {
			v = (v << 8) | uint64(c)
		}
		return v
	}
	objOffset := func(idx uint64) (uint64, bool) {
		if idx >= numObjects {
			return 0, false
		}
		p := offsetTableOffset + idx*uint64(offsetSize)
		off := readUint(b[p : p+uint64(offsetSize)])
		if off >= offsetTableOffset {
			return 0, false
		}
		return off, true
	}
	readCount := func(pos uint64, low byte) (uint64, uint64, bool) {
		if low < 0x0f {
			return uint64(low), pos, true
		}
		if pos >= offsetTableOffset {
			return 0, 0, false
		}
		m := b[pos]
		if m>>4 != 0x1 {
			return 0, 0, false
		}
		shift := m & 0x0f
		if shift > 3 {
			return 0, 0, false
		}
		n := uint64(1) << shift
		if pos+1+n > offsetTableOffset {
			return 0, 0, false
		}
		return readUint(b[pos+1 : pos+1+n]), pos + 1 + n, true
	}
	readString := func(idx uint64) (string, bool) {
		off, ok := objOffset(idx)
		if !ok {
			return "", false
		}
		m := b[off]
		kind := m >> 4
		count, start, ok := readCount(off+1, m&0x0f)
		if !ok || start > offsetTableOffset {
			return "", false
		}
		switch kind {
		case 0x5:
			if count > offsetTableOffset-start {
				return "", false
			}
			return string(b[start : start+count]), true
		case 0x6:
			if count > (offsetTableOffset-start)/2 {
				return "", false
			}
			u := make([]uint16, count)
			for i := uint64(0); i < count; i++ {
				u[i] = binary.BigEndian.Uint16(b[start+i*2 : start+i*2+2])
			}
			return string(utf16.Decode(u)), true
		default:
			return "", false
		}
	}

	topOff, ok := objOffset(topObject)
	if !ok || b[topOff]>>4 != 0xD {
		return "", false
	}
	count, pos, ok := readCount(topOff+1, b[topOff]&0x0f)
	if !ok || pos > offsetTableOffset || count > (offsetTableOffset-pos)/(2*uint64(refSize)) {
		return "", false
	}
	for i := uint64(0); i < count; i++ {
		kp := pos + i*uint64(refSize)
		keyRef := readUint(b[kp : kp+uint64(refSize)])
		k, ok := readString(keyRef)
		if !ok || k != wantKey {
			continue
		}
		vp := pos + (count+i)*uint64(refSize)
		valRef := readUint(b[vp : vp+uint64(refSize)])
		return readString(valRef)
	}
	return "", false
}

func validBPlistIntSize(n int) bool {
	return n == 1 || n == 2 || n == 4 || n == 8
}
