package module

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
)

// Linux: the package manager's own cleanups. apt and journald need root, so
// decruft shows the exact command and never runs it; unused Flatpak runtimes
// installed for the user are removed with flatpak itself.
func Linux() Module {
	return Module{ID: "system", Name: "System packages", Scan: scanLinux}
}

func scanLinux(ctx context.Context, env *Env) Result {
	var r Result
	sudo := func(it *item.Item, argv ...string) {
		it.Action = item.Action{Kind: item.Manual, Argv: append([]string{"sudo"}, argv...), How: "needs root: run it yourself"}
		it.Add("needs_sudo", item.Protected, "needs root; decruft shows the command and never runs sudo")
	}
	if apt, err := env.LookPath("apt-get"); err == nil {
		if it, ok := build(env, spec{source: "system", category: item.System, kind: "apt-cache", name: "apt downloaded packages",
			path: "/var/cache/apt/archives", explain: "Package files apt downloaded to install or upgrade."}); ok {
			sudo(&it, "apt-get", "clean")
			r.Items = append(r.Items, it)
		}
		if out, err := env.Output(ctx, nil, apt, "-s", "autoremove"); err == nil {
			var names []string
			for _, l := range strings.Split(string(out), "\n") {
				if f := strings.Fields(l); len(f) > 1 && f[0] == "Remv" {
					names = append(names, f[1])
				}
			}
			if len(names) > 0 {
				it, _ := build(env, spec{source: "system", category: item.System, kind: "apt-autoremove",
					name:    fmt.Sprintf("Unused dependencies (%d)", len(names)),
					explain: "Packages installed as dependencies that nothing needs any more: " + list(names, 6) + "."}, strings.Join(names, ","))
				sudo(&it, "apt-get", "autoremove")
				r.Items = append(r.Items, it)
			}
		}
	}
	if pacman, err := env.LookPath("pacman"); err == nil {
		r.Items = append(r.Items, pacmanItems(ctx, env, pacman, sudo)...)
	}
	if jc, err := env.LookPath("journalctl"); err == nil {
		if out, err := env.Output(ctx, nil, jc, "--disk-usage"); err == nil {
			// "Archived and active journals take up 1.2G in the file system."
			if f := strings.Fields(string(out)); len(f) > 0 {
				for i, w := range f {
					if w == "up" && i+1 < len(f) {
						if n := parseSize(f[i+1]); n > 0 {
							it, _ := build(env, spec{source: "system", category: item.System, kind: "journal", name: "System journal",
								explain: "systemd's logs. Vacuuming keeps the last two weeks."})
							it.Bytes = n
							sudo(&it, "journalctl", "--vacuum-time=2weeks")
							r.Items = append(r.Items, it)
						}
					}
				}
			}
		}
	}
	if fp, err := env.LookPath("flatpak"); err == nil {
		if out, err := env.Output(ctx, nil, fp, "list", "--user", "--runtime", "--columns=application"); err == nil && strings.TrimSpace(string(out)) != "" {
			it, _ := build(env, spec{source: "system", category: item.System, kind: "flatpak-unused", name: "Unused Flatpak runtimes (user)",
				argv: []string{fp, "uninstall", "--user", "--unused", "--noninteractive"}, level: item.Review,
				explain: "Runtimes and extensions no installed app uses any more. Size is unknown until Flatpak removes them."})
			r.Items = append(r.Items, it)
		}
	}
	if _, err := env.LookPath("dnf"); err == nil {
		if it, ok := build(env, spec{source: "system", category: item.System, kind: "dnf-cache", name: "dnf package cache",
			path: "/var/cache/dnf", explain: "Metadata and RPM packages cached by dnf."}); ok {
			sudo(&it, "dnf", "clean", "all")
			r.Items = append(r.Items, it)
		}
	}
	if _, err := env.LookPath("zypper"); err == nil {
		if it, ok := build(env, spec{source: "system", category: item.System, kind: "zypper-cache", name: "zypper package cache",
			path: "/var/cache/zypp", explain: "Metadata and RPM packages cached by openSUSE zypper."}); ok {
			sudo(&it, "zypper", "clean", "--all")
			r.Items = append(r.Items, it)
		}
	}
	if _, err := env.LookPath("apk"); err == nil {
		if it, ok := build(env, spec{source: "system", category: item.System, kind: "apk-cache", name: "Alpine apk cache",
			path: "/var/cache/apk", explain: "Downloaded Alpine Linux apk packages."}); ok {
			sudo(&it, "apk", "cache", "clean")
			r.Items = append(r.Items, it)
		}
	}
	for _, aur := range []struct{ name, dir string }{
		{"yay", filepath.Join(env.Home, ".cache", "yay")},
		{"paru", filepath.Join(env.Home, ".cache", "paru", "clone")},
	} {
		if !isDir(aur.dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "system", category: item.System, kind: aur.name + "-cache",
			name: aur.name + " AUR build cache", path: aur.dir,
			explain: "Cloned PKGBUILDs and built packages cached by " + aur.name + ".",
			regen:   aur.name + " re-clones on next upgrade (network)", regrows: true,
		}); ok {
			if env.IsRunning(aur.name, "makepkg") {
				it.Add("aur_running", item.Live, aur.name+"/makepkg is running")
			}
			r.Items = append(r.Items, it)
		}
	}
	if thumbs := filepath.Join(env.Home, ".cache", "thumbnails"); isDir(thumbs) {
		if it, ok := build(env, spec{
			source: "system", category: item.System, kind: "linux-thumbnails",
			name: "Desktop thumbnail cache", path: thumbs,
			explain: "Freedesktop file-manager thumbnail images.",
			regen:   "regenerated automatically by your file manager", regrows: true,
		}); ok {
			r.Items = append(r.Items, it)
		}
	}
	if nixGC, err := env.LookPath("nix-collect-garbage"); err == nil && isDir("/nix/store") {
		it, _ := build(env, spec{
			source: "system", category: item.System, kind: "nix-gc",
			name:  "Nix unreachable store paths",
			argv:  []string{nixGC},
			level: item.Review, upTo: true,
			explain: "Unreferenced packages in /nix/store that no active profile or GC root needs.",
			regen:   "nix build / nix shell (network or local build)",
		})
		it.Bytes, it.Frees = -1, -1
		if ps := env.AnyRunning("nix", "nix-build", "nix-shell"); len(ps) > 0 {
			it.Add("nix_running", item.Live, "Nix is running")
		}
		r.Items = append(r.Items, it)
	}
	return r
}

// pacmanItems: Arch's package cache, pruned by paccache (keeps the last three
// versions of each package, sized by its own dry run) or else pacman -Sc,
// and orphaned dependencies (pacman -Qdtq). Both need root: shown, never run.
func pacmanItems(ctx context.Context, env *Env, pacman string, sudo func(*item.Item, ...string)) []item.Item {
	var out []item.Item
	cache := "/var/cache/pacman/pkg"
	if conf, err := env.LookPath("pacman-conf"); err == nil {
		if b, err := env.Output(ctx, nil, conf, "CacheDir"); err == nil && firstLine(b) != "" {
			cache = firstLine(b)
		}
	}
	if it, ok := build(env, spec{source: "system", category: item.System, kind: "pacman-cache", name: "pacman package cache", path: cache,
		explain: "Package files pacman downloaded to install or upgrade. paccache keeps the last three versions of each, for downgrades."}); ok {
		argv := []string{"pacman", "-Sc"}
		if pc, err := env.LookPath("paccache"); err == nil {
			argv = []string{"paccache", "-r"}
			b, err := env.Output(ctx, nil, pc, "-d", "--nocolor")
			switch n := paccacheSaved(string(b)); {
			case err == nil && n >= 0:
				it.Bytes, it.Frees = n, n
			case err == nil && strings.Contains(string(b), "no candidate packages"):
				it.Bytes, it.Frees = 0, 0
			default:
				it.UpTo = true
			}
		} else {
			it.UpTo = true
		}
		sudo(&it, argv...)
		if it.Bytes > 0 {
			out = append(out, it)
		}
	}
	b, err := env.Output(ctx, nil, pacman, "-Qdtq")
	names := strings.Fields(string(b))
	if err != nil || len(names) == 0 {
		return out
	}
	it, _ := build(env, spec{source: "system", category: item.System, kind: "pacman-orphans",
		name:    fmt.Sprintf("Orphaned packages (%d)", len(names)),
		explain: "Packages installed as dependencies that nothing needs any more: " + list(names, 6) + "."}, strings.Join(names, ","))
	if info, err := env.Output(ctx, nil, append([]string{pacman, "-Qi"}, names...)...); err == nil {
		var n int64
		for _, l := range strings.Split(string(info), "\n") {
			if k, v, ok := strings.Cut(l, ":"); ok && strings.TrimSpace(k) == "Installed Size" {
				n += max(parseSize(v), 0)
			}
		}
		if n > 0 {
			it.Bytes, it.Frees = n, n
		}
	}
	sudo(&it, append([]string{"pacman", "-Rns"}, names...)...)
	return append(out, it)
}

// paccacheSaved reads "==> finished dry run: 12 candidates (disk space
// saved: 345.67 MiB)".
func paccacheSaved(s string) int64 {
	_, after, ok := strings.Cut(s, "disk space saved:")
	if !ok {
		return -1
	}
	v, _, _ := strings.Cut(after, ")")
	return parseSize(v)
}
