# decruft

Self-contained, cross-platform single-binary developer storage TUI/CLI for macOS, Linux, and Windows. One unified process snapshot and one workspace scan feed native modules covering Go, JS/TS/Node/Deno/Bun, Python & ML, Rust & Cargo, Flutter & Dart, Android & JVM (Gradle, Maven, sbt, Coursier), Xcode & Apple (DerivedData, Simulators, SwiftPM, CocoaPods), Polyglot languages (.NET, PHP, Ruby, C/C++/Zig/Bazel, Elixir, Godot, Unity, Playwright/Puppeteer/Cypress browsers, JetBrains & VS Code/Cursor/Windsurf caches), Containers & VMs (Docker, Podman, Colima, OrbStack, Lima, Vagrant, WSL2), Git & AI agent worktrees, OS package managers (Homebrew, apt, pacman, dnf, flatpak, nix, Scoop, WinGet, Chocolatey, Visual Studio), and AI agent data. Go + Bubble Tea v2 + Lip Gloss v2 + Bubbles v2 + harmonica + go-colorful.

## Layout
- `internal/procs`: cross-platform single process snapshot (macOS `ps`+`lsof`, Linux `/proc`, Windows CIM/tasklist) with command, args, and CWD matching.
- `internal/workspace`: single fast walk of project roots indexing multi-ecosystem manifests, lockfiles, git recency/tracking, linked git worktrees, and pinned toolchain/SDK versions (`GradleVersions`, `NDKVersions`, `NodeVersions`, `RustToolchains`, `FlutterVersions`, `PythonVersions`, `GoVersions`, `RubyVersions`, browser test runners).
- `internal/item`: Item model (level, action kind including `Command`, `Folder`, `Retire`, `Manual`, `None`, fingerprint `Seal()` + `Evidence`) and 13 CIEDE2000-distinct categories.
- `internal/module`: read-only native modules (`golang.go`, `node.go`, `python.go`, `huggingface.go`, `rust.go`, `flutter.go`, `android.go`, `ndk.go`, `xcode_darwin.go`, `polyglot.go`, `docker.go`, `worktrees.go`, `homebrew.go`, `linux.go`, `windows.go`, `agents.go`); `registry_<os>.go` selects platform modules. `docs/modules.md` documents commands and policies.
- `internal/inventory`: calls `env.Prepare(ctx)` once, runs every module in parallel, streams events, and deduplicates overlapping paths with worktree/rust/actionable precedence without double-counting outer informational containers.
- `internal/act`: the only code that mutates disk. Re-snapshots live processes, re-reads the module without sizing, verifies fingerprint match, guards folder removals (absolute, inside home, ≥3 levels deep, non-symlink), retires worktrees with a `.decruft-rescue.bundle` into Trash + `git worktree prune`, reports partial frees on failure, and measures statfs before/after.
- `internal/disk`, `internal/report`, `internal/ui`, `internal/size`, `internal/format`, `internal/pathx`, `internal/trash`.

## Invariants
- Official cleanup commands are used when available (absolute path from LookPath, fixed argv, quiet env, stdin closed); guarded folder removal handles rebuildable project artifacts and clearly orphaned caches (deleted when safe, moved to Trash when review). `sudo` commands and managed VM/agent data are shown only, never run.
- Live processes (running Go builds/gopls, Cargo/rustc, uv/pip, Gradle daemon, Xcode, Android Studio, emulators, active project processes) mark affected items `Live` and block selection and `--yes`.
- Every action re-reads its module with a fresh process snapshot and refuses on fingerprint mismatch.
- `--list`, `--json`, `--dry-run` never change anything; `--yes` takes `Item.Auto()` only (safe items freeing >0 B, never review or live). Retired worktrees always go to the Trash with a git rescue bundle even with `--permanent`.
- No state, config, or network. JSON writes home paths as `~/…`.

## Verify
`gofmt -l .` (empty), `go vet ./...`, `GOOS=linux go vet ./...`, `GOOS=windows go vet ./...`, `go test -race ./...`, `go run honnef.co/go/tools/cmd/staticcheck@latest ./...`, `go run golang.org/x/vuln/cmd/govulncheck@latest ./...`.
