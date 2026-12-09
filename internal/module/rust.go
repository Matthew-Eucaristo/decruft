package module

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Rust() Module {
	return Module{ID: "rust", Name: "Rust & Cargo", Scan: scanRust}
}

func scanRust(ctx context.Context, env *Env) Result {
	var r Result
	now := env.Clock()
	rustActive := env.AnyRunning("cargo", "rustc", "rust-analyzer", "clippy-driver", "rustdoc")
	rustupActive := env.AnyRunning("rustup")

	if env.Workspace != nil {
		for _, p := range env.Workspace.Projects {
			if !p.HasEco(workspace.EcoRust) || env.Workspace.InsideWorktree(p.Path) {
				continue
			}
			target := filepath.Join(p.Path, "target")
			if !isCargoTargetDir(target) {
				continue
			}
			it, ok := build(env, spec{
				source: "rust", category: item.Rust, kind: "cargo-target",
				name: p.Name + " · target", path: target,
				explain: "Cargo build artifacts and incremental compilation cache.",
				regen:   "cargo build",
			})
			if !ok {
				continue
			}
			if p.ActiveWithin(7*24*time.Hour, now) {
				it.Add("recent_project", item.Review, "project changed in the last 7 days; rebuilding takes time")
			}
			if ps := env.ProcsInside(p.Path); len(ps) > 0 {
				it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if shared := env.Getenv("CARGO_TARGET_DIR"); shared != "" && isCargoTargetDir(shared) {
		if it, ok := build(env, spec{
			source: "rust", category: item.Rust, kind: "cargo-shared-target",
			name: "Shared Cargo target dir", path: shared, level: item.Review,
			explain: "Shared CARGO_TARGET_DIR reused across Rust projects.",
			regen:   "the next cargo build", regrows: true,
		}); ok {
			if len(rustActive) > 0 {
				it.Add("rust_running", item.Live, "Rust toolchain running ("+procs.FormatList(rustActive, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	cargoHome := env.Getenv("CARGO_HOME")
	if cargoHome == "" {
		cargoHome = filepath.Join(env.Home, ".cargo")
	}
	for _, entry := range []struct {
		sub, kind, name, explain, regen string
		level                           item.Level
	}{
		{filepath.Join("registry", "src"), "cargo-registry-src", "Cargo extracted crate sources", "Unpacked crate source trees; Cargo re-extracts them offline from registry/cache.", "cargo build (offline re-extract)", item.Safe},
		{filepath.Join("registry", "cache"), "cargo-registry-cache", "Cargo downloaded crates", "Compressed .crate archives cached from crates.io.", "cargo fetch / cargo build (network)", item.Review},
		{filepath.Join("registry", "index"), "cargo-registry-index", "Cargo registry index", "Cached crates.io index metadata.", "cargo update / build (network)", item.Review},
		{filepath.Join("git", "checkouts"), "cargo-git-checkouts", "Cargo git checkouts", "Checked-out git dependencies; Cargo re-extracts them from git/db.", "cargo build", item.Safe},
		{filepath.Join("git", "db"), "cargo-git-db", "Cargo git database", "Bare git clones of git dependencies.", "cargo build (network)", item.Review},
	} {
		dir := filepath.Join(cargoHome, entry.sub)
		if !isDir(dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "rust", category: item.Rust, kind: entry.kind, name: entry.name, path: dir,
			level: entry.level, explain: entry.explain, regen: entry.regen, regrows: true,
		}); ok {
			if len(rustActive) > 0 {
				it.Add("rust_running", item.Live, "Cargo/rustc is running ("+procs.FormatList(rustActive, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	rustupHome := env.Getenv("RUSTUP_HOME")
	if rustupHome == "" {
		rustupHome = filepath.Join(env.Home, ".rustup")
	}
	for _, sub := range []string{"downloads", "tmp"} {
		dir := filepath.Join(rustupHome, sub)
		if !isDir(dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "rust", category: item.Rust, kind: "rustup-" + sub, name: "rustup " + sub, path: dir,
			explain: "Temporary archives left behind by rustup downloads.",
			regen:   "rustup downloads again as needed",
		}); ok {
			if len(rustupActive) > 0 {
				it.Add("rustup_running", item.Live, "rustup is running ("+procs.FormatList(rustupActive, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}

	if rustupBin, err := env.LookPath("rustup"); err == nil {
		if out, err := env.Output(ctx, nil, rustupBin, "toolchain", "list"); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				isDefault := strings.Contains(line, "(default)") || strings.Contains(line, "(active")
				name := strings.Fields(line)[0]
				tcDir := filepath.Join(rustupHome, "toolchains", name)
				if !isDir(tcDir) {
					continue
				}
				if docsDir := filepath.Join(tcDir, "share", "doc", "rust", "html"); isDir(docsDir) {
					if it, ok := build(env, spec{
						source: "rust", category: item.Rust, kind: "rust-docs",
						name: "Rust offline docs · " + name, path: docsDir,
						argv:    []string{rustupBin, "component", "remove", "rust-docs", "--toolchain", name},
						level:   item.Review,
						explain: "Offline HTML documentation bundled with this Rust toolchain.",
						regen:   "rustup component add rust-docs --toolchain " + name,
					}); ok {
						if len(rustupActive) > 0 {
							it.Add("rustup_running", item.Live, "rustup is running")
						}
						r.Items = append(r.Items, it)
					}
				}
				it, ok := build(env, spec{
					source: "rust", category: item.Rust, kind: "rustup-toolchain",
					name: "Rust toolchain · " + name, path: tcDir,
					argv:    []string{rustupBin, "toolchain", "uninstall", name},
					level:   item.Review,
					explain: "Installed Rust compiler toolchain managed by rustup.",
					regen:   "rustup toolchain install " + name,
				})
				if !ok {
					continue
				}
				if isDefault {
					it.Action = item.Action{Kind: item.None, How: "default Rust toolchain"}
					it.Add("default_toolchain", item.Protected, "default/active rustup toolchain")
				} else if users := matchRustToolchainUsers(env.Workspace, name); len(users) > 0 {
					it.Add("used_by_projects", item.Review, "pinned in rust-toolchain by "+list(users, 4))
				} else {
					it.Add("unused_toolchain", item.Review, "not default and not pinned by any scanned project")
				}
				if len(rustActive) > 0 || len(rustupActive) > 0 {
					it.Add("rust_running", item.Live, "Rust/rustup process is running")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	sccacheDir := env.Getenv("SCCACHE_DIR")
	if sccacheDir == "" {
		switch env.OS {
		case "darwin":
			sccacheDir = filepath.Join(env.Home, "Library", "Caches", "Mozilla.sccache")
		case "windows":
			sccacheDir = userCacheDir(env, "Mozilla", "sccache", "cache")
		default:
			sccacheDir = userCacheDir(env, "sccache")
		}
	}
	if isDir(sccacheDir) {
		if it, ok := build(env, spec{
			source: "rust", category: item.Rust, kind: "sccache", name: "sccache compilation cache", path: sccacheDir,
			level:   item.Review,
			explain: "Shared compiler cache used by Rust, C and C++ builds.",
			regen:   "sccache repopulates as you compile", regrows: true,
		}); ok {
			if ps := env.AnyRunning("sccache"); len(ps) > 0 {
				it.Add("sccache_running", item.Live, "sccache daemon is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}
	return r
}

func isCargoTargetDir(dir string) bool {
	if !isDir(dir) {
		return false
	}
	if b, err := os.ReadFile(filepath.Join(dir, "CACHEDIR.TAG")); err == nil && strings.Contains(string(b), "Signature: 8a477f597d28d172789f06886806bc55") {
		return true
	}
	for _, marker := range []string{".rustc_info.json", ".cargo-lock"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}

func matchRustToolchainUsers(idx *workspace.Index, tc string) []string {
	if idx == nil {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for ch, projs := range idx.RustToolchains {
		if ch == tc || strings.HasPrefix(tc, ch+"-") {
			for _, p := range projs {
				if !seen[p] {
					seen[p] = true
					out = append(out, p)
				}
			}
		}
	}
	return out
}
