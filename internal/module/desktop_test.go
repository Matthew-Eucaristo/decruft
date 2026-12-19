package module

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
)

func TestDesktopBrowsersLiveVsIdle(t *testing.T) {
	home := t.TempDir()
	mkdir(t, home, "Library", "Caches", "Google", "Chrome")
	mkdir(t, home, "Library", "Caches", "company.thebrowser.Browser")
	mkdir(t, home, "Library", "Caches", "Firefox", "Profiles", "abc.default-release", "cache2")
	mkdir(t, home, "Library", "Application Support", "Google", "Chrome", "Default")

	env := fakeEnv(t, nil)
	env.Home = home
	env.OS = "darwin"
	env.Procs = &procs.Table{SelfPID: 999}

	res := Desktop().Scan(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range res.Items {
		byName[it.Name] = it
	}
	for _, name := range []string{"Chrome browser cache", "Arc browser cache", "Firefox cache · abc.default-release"} {
		it, ok := byName[name]
		if !ok || it.Level != item.Safe || it.Category != item.System {
			t.Fatalf("idle %s: want review/system, got %+v", name, it)
		}
	}
	for _, it := range res.Items {
		if strings.Contains(it.Path, "Application Support") {
			t.Fatalf("browser profile data must never be scanned: %+v", it)
		}
	}

	env.Procs = &procs.Table{
		SelfPID: 999,
		Procs:   []procs.Proc{{PID: 101, Command: "Google Chrome"}},
	}
	resLive := Desktop().Scan(context.Background(), env)
	byName = map[string]item.Item{}
	for _, it := range resLive.Items {
		byName[it.Name] = it
	}
	if got := byName["Chrome browser cache"]; got.Level != item.Live || !got.Has("browser_running") {
		t.Fatalf("running Chrome should be live: %+v", got)
	}
	if got := byName["Arc browser cache"]; got.Level != item.Safe {
		t.Fatalf("idle Arc should stay safe when only Chrome runs: %+v", got)
	}
}

func TestDesktopBrowsersLinuxAndWindows(t *testing.T) {
	linuxHome := t.TempDir()
	mkdir(t, linuxHome, ".cache", "google-chrome")
	mkdir(t, linuxHome, ".cache", "chromium")
	mkdir(t, linuxHome, ".cache", "mozilla", "firefox", "p1.default", "cache2")
	env := fakeEnv(t, nil)
	env.Home = linuxHome
	env.OS = "linux"
	env.Procs = &procs.Table{
		SelfPID: 999,
		Procs:   []procs.Proc{{PID: 42, Command: "firefox-esr"}},
	}
	res := Desktop().Scan(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range res.Items {
		byName[it.Name] = it
	}
	if byName["Chrome browser cache"].Level != item.Safe || byName["Chromium browser cache"].Level != item.Safe {
		t.Fatalf("linux idle browsers: %+v", byName)
	}
	if byName["Firefox cache · p1.default"].Level != item.Live {
		t.Fatalf("linux running firefox should be live: %+v", byName["Firefox cache · p1.default"])
	}

	winHome := t.TempDir()
	local := mkdir(t, winHome, "AppData", "Local")
	mkdir(t, local, "Google", "Chrome", "User Data", "Default", "Cache")
	mkdir(t, local, "Microsoft", "Edge", "User Data", "Default", "Cache")
	mkdir(t, local, "foo-updater")
	wenv := fakeEnv(t, nil)
	wenv.Home = winHome
	wenv.OS = "windows"
	wenv.Getenv = func(k string) string {
		if k == "LOCALAPPDATA" {
			return local
		}
		return ""
	}
	wenv.Procs = &procs.Table{
		SelfPID: 999,
		Procs:   []procs.Proc{{PID: 55, Command: "chrome.exe"}},
	}
	wres := Desktop().Scan(context.Background(), wenv)
	wByName := map[string]item.Item{}
	for _, it := range wres.Items {
		wByName[it.Name] = it
	}
	if wByName["Chrome browser cache"].Level != item.Live {
		t.Fatalf("windows running chrome should be live: %+v", wByName["Chrome browser cache"])
	}
	if wByName["Microsoft Edge browser cache"].Level != item.Safe {
		t.Fatalf("windows idle edge should be safe: %+v", wByName["Microsoft Edge browser cache"])
	}
	if wByName["Updater cache · foo-updater"].Level != item.Review {
		t.Fatalf("windows updater cache should require review: %+v", wByName["Updater cache · foo-updater"])
	}
}

func TestDesktopAndroidStudioOldVsLatest(t *testing.T) {
	home := t.TempDir()
	mkdir(t, home, "Library", "Caches", "Google", "AndroidStudio2024.2")
	mkdir(t, home, "Library", "Caches", "Google", "AndroidStudio2024.10")
	mkdir(t, home, "Library", "Caches", "Google", "AndroidStudio2025.1")

	env := fakeEnv(t, nil)
	env.Home = home
	env.OS = "darwin"
	env.Procs = &procs.Table{SelfPID: 999}

	res := Desktop().Scan(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range res.Items {
		byName[it.Name] = it
	}
	for _, old := range []string{"Android Studio cache · AndroidStudio2024.2", "Android Studio cache · AndroidStudio2024.10"} {
		it := byName[old]
		if it.Level != item.Review || it.Category != item.Android {
			t.Fatalf("old %s: want review/android, got %+v", old, it)
		}
	}
	latest := byName["Android Studio cache · AndroidStudio2025.1"]
	if latest.Level != item.Review || latest.Category != item.Android {
		t.Fatalf("latest Android Studio cache: want review/android, got %+v", latest)
	}

	env.Procs = &procs.Table{
		SelfPID: 999,
		Procs:   []procs.Proc{{PID: 77, Command: "studio"}},
	}
	for _, it := range Desktop().Scan(context.Background(), env).Items {
		if it.Kind == "android-studio-cache" && it.Level != item.Live {
			t.Fatalf("running studio should mark %s live: %+v", it.Name, it)
		}
	}
}

func TestDesktopAppCachesUpdaterLogsAndAppleCaches(t *testing.T) {
	home := t.TempDir()
	mkdir(t, home, "Library", "Application Support", "Slack", "Cache")
	mkdir(t, home, "Library", "Application Support", "Slack", "Code Cache")
	mkdir(t, home, "Library", "Application Support", "Slack", "Local Storage")
	mkdir(t, home, "Library", "Application Support", "obsidian", "GPUCache")
	mkdir(t, home, "Library", "Caches", "slack-updater")
	mkdir(t, home, "Library", "Caches", "com.cursor.ShipIt")
	mkdir(t, home, "Library", "Caches", "com.apple.amp.itmstransporter")
	mkdir(t, home, "Library", "Caches", "GeoServices")
	mkdir(t, home, "Library", "Logs", "DiagnosticReports")
	mkdir(t, home, "Library", "Logs", "Claude")

	env := fakeEnv(t, nil)
	env.Home = home
	env.OS = "darwin"
	env.Procs = &procs.Table{
		SelfPID: 999,
		Procs: []procs.Proc{
			{PID: 10, Command: "Slack"},
			{PID: 11, Command: "Claude"},
		},
	}

	res := Desktop().Scan(context.Background(), env)
	byName := map[string]item.Item{}
	for _, it := range res.Items {
		byName[it.Name] = it
		if strings.Contains(it.Path, "Local Storage") {
			t.Fatalf("app session state must never be scanned: %+v", it)
		}
	}
	if byName["Slack · HTTP cache"].Level != item.Live || byName["Slack · V8 code cache"].Level != item.Live {
		t.Fatalf("running Slack caches should be live: %+v", byName)
	}
	if byName["Obsidian · GPU shader cache"].Level != item.Safe || byName["Obsidian · GPU shader cache"].Category != item.System {
		t.Fatalf("idle Obsidian GPUCache should be safe/system: %+v", byName["Obsidian · GPU shader cache"])
	}
	if byName["Updater cache · slack-updater"].Level != item.Review || byName["Updater cache · com.cursor.ShipIt"].Level != item.Review {
		t.Fatalf("updater caches should require review: %+v", byName)
	}
	if byName["App Store Transporter cache"].Level != item.Review || byName["App Store Transporter cache"].Category != item.Xcode {
		t.Fatalf("itmstransporter should require review/xcode: %+v", byName["App Store Transporter cache"])
	}
	if byName["Apple Maps GeoServices cache"].Level != item.Review || byName["Apple Maps GeoServices cache"].Category != item.System {
		t.Fatalf("GeoServices should require review/system: %+v", byName["Apple Maps GeoServices cache"])
	}
	if it := byName["Diagnostic reports logs"]; it.Level != item.Review || it.Auto() {
		t.Fatalf("DiagnosticReports require review: %+v", byName["Diagnostic reports logs"])
	}
	if byName["Claude app logs"].Level != item.Live {
		t.Fatalf("Claude logs should be live while Claude runs: %+v", byName["Claude app logs"])
	}
}

func TestDesktopOrphanedSavedState(t *testing.T) {
	home := t.TempDir()

	xmlApp := mkdir(t, home, "Applications", "InstalledXML.app", "Contents")
	mustWriteFile(t, filepath.Join(xmlApp, "Info.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key>
<string>com.example.installedxml</string>
</dict></plist>`)

	binApp := mkdir(t, home, "Applications", "InstalledBin.app", "Contents")
	if err := os.WriteFile(filepath.Join(binApp, "Info.plist"), makeBPlistDict("CFBundleIdentifier", "com.example.installedbin"), 0o644); err != nil {
		t.Fatal(err)
	}

	mkdir(t, home, "Library", "Saved Application State", "com.example.installedxml.savedState")
	mkdir(t, home, "Library", "Saved Application State", "com.example.installedbin.savedState")
	mkdir(t, home, "Library", "Saved Application State", "com.apple.Preview.savedState")
	mkdir(t, home, "Library", "Saved Application State", "com.example.uninstalled.savedState")

	env := fakeEnv(t, nil)
	env.Home = home
	env.OS = "darwin"
	env.Procs = &procs.Table{SelfPID: 999}

	res := Desktop().Scan(context.Background(), env)
	var saved []item.Item
	for _, it := range res.Items {
		if it.Kind == "orphaned-saved-state" {
			saved = append(saved, it)
		}
	}
	if len(saved) != 1 {
		t.Fatalf("want exactly 1 orphaned savedState, got %+v", saved)
	}
	got := saved[0]
	if got.Name != "Saved state · com.example.uninstalled" || got.Level != item.Review || got.Category != item.System {
		t.Fatalf("unexpected orphaned savedState item: %+v", got)
	}
	if !strings.Contains(got.Explain, "no longer in Applications") {
		t.Fatalf("unexpected explain: %q", got.Explain)
	}
}

func TestPolyglotArduino15StagingVsPackages(t *testing.T) {
	for _, tc := range []struct {
		goos string
		rel  []string
	}{
		{"darwin", []string{"Library", "Arduino15"}},
		{"linux", []string{".arduino15"}},
		{"windows", []string{"AppData", "Local", "Arduino15"}},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			home := t.TempDir()
			base := mkdir(t, append([]string{home}, tc.rel...)...)
			mkdir(t, base, "staging")
			mkdir(t, base, "packages")

			env := fakeEnv(t, nil)
			env.Home = home
			env.OS = tc.goos
			env.Procs = &procs.Table{SelfPID: 999}

			res := Polyglot().Scan(context.Background(), env)
			byKind := map[string]item.Item{}
			for _, it := range res.Items {
				byKind[it.Kind] = it
			}
			if got := byKind["arduino15-staging"]; got.Level != item.Review || got.Category != item.Packages {
				t.Fatalf("staging: want review/packages, got %+v", got)
			}
			if got := byKind["arduino15-packages"]; got.Level != item.Review || got.Category != item.Packages {
				t.Fatalf("packages: want review/packages, got %+v", got)
			}

			env.Procs = &procs.Table{
				SelfPID: 999,
				Procs:   []procs.Proc{{PID: 88, Command: "Arduino IDE"}},
			}
			for _, it := range Polyglot().Scan(context.Background(), env).Items {
				if (it.Kind == "arduino15-staging" || it.Kind == "arduino15-packages") && it.Level != item.Live {
					t.Fatalf("running Arduino IDE should mark %s live: %+v", it.Kind, it)
				}
			}
		})
	}
}

func TestNodeSupersededPnpmStoreVersions(t *testing.T) {
	home := t.TempDir()
	storeRoot := mkdir(t, home, "Library", "pnpm", "store")
	v3 := mkdir(t, storeRoot, "v3")
	v10 := mkdir(t, storeRoot, "v10")
	mkdir(t, storeRoot, "v11")

	env := fakeEnv(t, map[string]string{
		"pnpm store path": v10 + "\n",
	})
	env.Home = home
	env.OS = "darwin"
	env.Procs = &procs.Table{SelfPID: 999}

	res := Node().Scan(context.Background(), env)
	byKind := map[string][]item.Item{}
	for _, it := range res.Items {
		byKind[it.Kind] = append(byKind[it.Kind], it)
	}
	if len(byKind["pnpm-store"]) != 1 || byKind["pnpm-store"][0].Path != v10 {
		t.Fatalf("active pnpm store: %+v", byKind["pnpm-store"])
	}
	if len(byKind["pnpm-old-store"]) != 1 {
		t.Fatalf("want exactly 1 superseded old pnpm store (v3), got %+v", byKind["pnpm-old-store"])
	}
	old := byKind["pnpm-old-store"][0]
	if old.Path != v3 || old.Level != item.Review || old.Action.Kind != item.Folder || !strings.Contains(old.Explain, "superseded") {
		t.Fatalf("unexpected old pnpm store item: %+v", old)
	}
}

func makeBPlistDict(key, val string) []byte {
	var buf []byte
	buf = append(buf, []byte("bplist00")...)
	off0 := len(buf)
	buf = append(buf, 0xD1, 0x01, 0x02)
	writeASCII := func(s string) int {
		off := len(buf)
		if len(s) < 15 {
			buf = append(buf, byte(0x50|len(s)))
		} else {
			buf = append(buf, 0x5F, 0x10, byte(len(s)))
		}
		buf = append(buf, []byte(s)...)
		return off
	}
	off1 := writeASCII(key)
	off2 := writeASCII(val)
	offTable := len(buf)
	buf = append(buf, byte(off0), byte(off1), byte(off2))
	trailer := make([]byte, 32)
	trailer[6] = 1
	trailer[7] = 1
	binary.BigEndian.PutUint64(trailer[8:16], 3)
	binary.BigEndian.PutUint64(trailer[16:24], 0)
	binary.BigEndian.PutUint64(trailer[24:32], uint64(offTable))
	buf = append(buf, trailer...)
	return buf
}
