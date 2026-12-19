package module

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
)

func Windows() Module {
	return Module{ID: "system", Name: "OS & Packages", Scan: scanWindows}
}

func scanWindows(_ context.Context, env *Env) Result {
	var r Result
	localApp := env.Getenv("LOCALAPPDATA")
	if localApp == "" {
		localApp = filepath.Join(env.Home, "AppData", "Local")
	}

	// Scoop cache
	scoopRoot := env.Getenv("SCOOP")
	if scoopRoot == "" {
		scoopRoot = filepath.Join(env.Home, "scoop")
	}
	if scoopCache := filepath.Join(scoopRoot, "cache"); isDir(scoopCache) {
		s := spec{
			source: "system", category: item.System, kind: "scoop-cache",
			name: "Scoop download cache", path: scoopCache,
			explain: "Installer archives downloaded by Scoop.",
			regen:   "scoop downloads again on reinstall (network)", regrows: true,
		}
		if scoop, err := env.LookPath("scoop"); err == nil {
			s.argv = []string{scoop, "cache", "rm", "*"}
		}
		if it, ok := build(env, s); ok {
			if ps := env.AnyRunning("scoop"); len(ps) > 0 {
				it.Add("scoop_running", item.Live, "Scoop is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// WinGet download temp cache
	if wingetTmp := filepath.Join(localApp, "Temp", "WinGet"); isDir(wingetTmp) {
		if it, ok := build(env, spec{
			source: "system", category: item.System, kind: "winget-cache",
			name: "WinGet download cache", path: wingetTmp,
			explain: "Temporary installer files downloaded by winget.",
			regen:   "winget re-downloads installers on demand", regrows: true,
		}); ok {
			if ps := env.AnyRunning("winget"); len(ps) > 0 {
				it.Add("winget_running", item.Live, "winget is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// Chocolatey user temp cache
	if chocoTmp := filepath.Join(localApp, "Temp", "chocolatey"); isDir(chocoTmp) {
		if it, ok := build(env, spec{
			source: "system", category: item.System, kind: "choco-cache",
			name: "Chocolatey temp cache", path: chocoTmp,
			explain: "Temporary package downloads left by Chocolatey.",
			regen:   "choco re-downloads packages on demand", regrows: true,
		}); ok {
			if ps := env.AnyRunning("choco"); len(ps) > 0 {
				it.Add("choco_running", item.Live, "Chocolatey is running")
			}
			r.Items = append(r.Items, it)
		}
	}

	// Visual Studio component caches
	vsBase := filepath.Join(localApp, "Microsoft", "VisualStudio")
	for _, verDir := range subdirs(vsBase) {
		for _, sub := range []string{"ComponentModelCache", "ImageLibrary"} {
			dir := filepath.Join(verDir, sub)
			if !isDir(dir) {
				continue
			}
			if it, ok := build(env, spec{
				source: "system", category: item.System, kind: "vs-cache",
				name: "Visual Studio " + filepath.Base(verDir) + " · " + sub, path: dir,
				level:   item.Review,
				explain: "Visual Studio IDE MEF/component cache.",
				regen:   "Visual Studio rebuilds it on next launch", regrows: true,
			}); ok {
				if ps := env.AnyRunning("devenv", "MSBuild"); len(ps) > 0 {
					it.Add("vs_running", item.Live, "Visual Studio/MSBuild is running ("+procs.FormatList(ps, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	// Windows CrashDumps
	if dumps := filepath.Join(localApp, "CrashDumps"); isDir(dumps) {
		if it, ok := build(env, spec{
			source: "system", category: item.System, kind: "windows-crashdumps",
			name: "Windows crash dumps", path: dumps, level: item.Protected,
			explain: "Application crash minidumps saved in LocalAppData\\CrashDumps.",
			regen:   "each dump is unique and cannot be recreated",
		}); ok {
			it.Action = item.Action{Kind: item.None, How: "Keep for debugging. Inspect individual dumps manually."}
			r.Items = append(r.Items, it)
		}
	}

	// WSL2 virtual disks (ext4.vhdx) — distros + Docker Desktop WSL2 data disk
	wslRunning := env.AnyRunning("vmmem", "vmmemWSL", "wsl", "wslhost")
	addVHDX := func(vhdx, label string) {
		if fi, err := os.Lstat(vhdx); err == nil && fi.Mode().IsRegular() {
			if it, ok := build(env, spec{
				source: "system", category: item.Containers, kind: "wsl-vhdx",
				name: "WSL2 virtual disk · " + label, path: vhdx,
				level:   item.Protected,
				explain: "Sparse ext4 virtual disk for WSL2 (grows automatically, rarely shrinks on its own).",
			}); ok {
				it.Action = item.Action{Kind: item.Manual, How: "run `wsl --shutdown`, then compact with `Optimize-VHD -Path <vhdx> -Mode Full` (Admin PowerShell) or `wsl --manage <distro> --set-sparse true`"}
				it.Add("wsl_disk", item.Protected, "contains the Linux filesystem; compact instead of deleting")
				if len(wslRunning) > 0 {
					it.Add("wsl_running", item.Live, "WSL2 is running ("+procs.FormatList(wslRunning, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
	}
	for _, pkgDir := range subdirs(filepath.Join(localApp, "Packages")) {
		distro := filepath.Base(pkgDir)
		if i := strings.IndexByte(distro, '_'); i > 0 {
			distro = distro[:i]
		}
		addVHDX(filepath.Join(pkgDir, "LocalState", "ext4.vhdx"), distro)
	}
	for _, sub := range subdirs(filepath.Join(localApp, "Docker", "wsl")) {
		addVHDX(filepath.Join(sub, "ext4.vhdx"), "Docker "+filepath.Base(sub))
	}
	return r
}
