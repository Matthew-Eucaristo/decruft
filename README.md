# decruft

**See everything your developer machine has accumulated, and reclaim it safely from one single binary.**

decruft is a cross-platform storage analyzer and adaptive cleaner for programmers on **macOS, Linux, and Windows**. One single zero-dependency Go binary performs a single fast workspace & live-process scan to differentiate what is actively in use, what is pinned by your projects, and what is genuinely orphaned or rebuildable across every major language, framework, SDK, cache, container runtime, IDE, and git worktree.

![decruft scanning a synthetic developer machine: the storage bar by category, the Xcode list with safety labels and the exact command per item, a treemap, then safe items with positive estimates cleaned, the bars springing to their new sizes and a receipt with free space measured before and after](demo/demo.gif)

**Website:** [matthew-eucaristo.github.io/decruft](https://matthew-eucaristo.github.io/decruft/)

decruft never contacts the network itself and writes no config, cache, or state.

## Install

```sh
brew install matthew-eucaristo/tap/decruft
```

Or with Go 1.26+:

```sh
go install github.com/Matthew-Eucaristo/decruft@latest
```

Prebuilt single-binary archives for macOS, Linux, and Windows are on the [releases page](https://github.com/Matthew-Eucaristo/decruft/releases). No external helper tools are required.

## Use

```sh
decruft                  # interactive TUI
decruft --dry-run        # interactive, but nothing changes
decruft --list           # plain table, read-only (default when not a terminal)
decruft --json           # machine-readable, read-only; home paths written as ~/…
decruft --yes            # headless: clean safe items with positive estimates (never review or live items)
decruft --permanent      # also delete review folders instead of moving to Trash (worktrees still go to Trash)
decruft ~/work ~/side    # explicit project roots (default: ~/dev or common dev folders)
```

For a narrower cleanup, inspect `decruft --json` and copy the `fingerprint` of each safe item you want. Preview with `decruft --dry-run --only "$fingerprint"`. Remove `--dry-run` to apply and repeat `--only` for more items. Keep the same project roots. If any requested fingerprint is missing or ineligible at scan time, the whole selection is refused before cleanup starts. Each item is checked again before its own action. Fingerprints identify the target and its safety evidence, not a file-by-file snapshot.

## What it covers (macOS, Linux & Windows)

- **Go**: `go clean -cache`, `go clean -modcache`, `golangci-lint cache clean`, `gopls`, `staticcheck`, `goimports`, and `govulncheck` caches — with live `go`/`compile`/`link`/`vet`/`gopls` detection so active builds are never raced mid-flight.
- **JS / TS & Node / Deno / Bun**: 50+ framework build & cache rules (`node_modules` with lockfile & post-install patch checks, `.next` with standalone detection, `.nuxt`, `.nitro`, `.output`, `.svelte-kit`, `.astro`, `.angular/cache`, `.turbo/cache`, `.nx`, `.moon`, `.parcel-cache`, `.expo`, `.docusaurus`, `.vitepress`, `.react-router`, `.vinxi`, `.tanstack`, `.wrangler`, `.vercel/output`, `.netlify`, `.serverless`, `.sst`, `cdk.out`, `.mastra`, `.medusa`, `.strapi`, Gatsby `.cache`, `.firebase`, Playwright/Cypress outputs, React Native/Capacitor/Tauri/Hardhat/Remotion), plus `pnpm` store (including superseded older `v*` stores) & metadata cache, `npm`, `npx`, `yarn`, `bun`, `deno`, `node-gyp`, `corepack`, React Native, Firebase, Prisma, SWC, Electron, Biome, `pkg`, `chrome-devtools-mcp`, and `nvm`/`fnm` runtimes cross-referenced against `.nvmrc`/`.node-version`/`engines.node`.
- **Python & ML & Local LLMs**: `uv cache prune`, `pip cache purge`, `poetry cache clear`, `conda`/`mamba`/`micromamba clean`, `pdm cache clear`, `pipx`, `ruff`, `pre-commit`, `puccinialin`, project `.venv`/`venv`/`.pytest_cache`/`.mypy_cache`/`.ruff_cache`/`.tox`/`.nox`/`__pycache__`, Hugging Face (`hf cache prune` & per-repo `hf cache rm` + offline fallback), Ollama models (`ollama rm`, live check via `ollama ps`), LM Studio models, llama.cpp, GPT4All, FastEmbed, PyTorch, Whisper, Keras, MLX, and Matplotlib caches.
- **Rust & Cargo**: Cargo-tagged `target/` folders, shared `CARGO_TARGET_DIR`, `$CARGO_HOME` registry & git caches, `$RUSTUP_HOME` downloads/tmp, `rustup` toolchains cross-referenced against `rust-toolchain(.toml)`, `rust-docs`, and `sccache`.
- **Flutter & Dart**: project `build/`, `.dart_tool/`, platform `ephemeral/`, `.pub-cache`, and FVM SDK versions cross-referenced against `.fvmrc`/`.fvm/fvm_config.json`.
- **Android & JVM**: Android SDK NDKs (cross-referenced against Gradle/Flutter/RN projects), system images (cross-referenced against local AVDs), AVD emulators, Android Studio caches (detecting superseded old versions vs current), smart per-version Gradle caches & wrapper distributions (cross-referenced against `gradle-wrapper.properties` so orphaned versions require review and active versions name their projects), Maven `~/.m2/repository`, Ivy, Coursier, and standalone Gradle/Maven/sbt project builds.
- **Xcode & Apple (macOS)**: DerivedData (with project existence & last-opened info), DeviceSupport, Archives (protected), Simulator devices & runtimes, Xcode Previews, CoreSimulator caches, App Store Transporter cache, SwiftPM global cache & project `.build/`, CocoaPods cache, and Carthage cache.
- **Other Languages, Browsers & IDEs**: .NET/NuGet (`dotnet nuget locals`, `bin/`+`obj/`), PHP/Composer (`composer clear-cache`, `vendor/`), Ruby/Bundler (`vendor/bundle`), C/C++ (`ccache`, CMake `cmake-build-*`, Conan), Zig (`.zig-cache`, `zig-out`, `~/.cache/zig`), Arduino & Arduino15 (`staging/` archives and `packages/` board toolchains), DotSlash, Terraform provider cache, Haskell Cabal, OCaml opam, Julia, mise, Bazel, Elixir/Mix (`_build/`, `deps/`, Hex), Godot (`.godot/`), Unity (`Library/`), Playwright/Puppeteer/Cypress browsers (cross-referenced against projects!), JetBrains IDE caches (detecting superseded old versions vs current!), and VS Code/Cursor/Windsurf caches.
- **Desktop, Browsers & Logs**: pure HTTP/code/GPU browser caches (Chrome, Chrome Headless, Chromium, Brave, Arc, Edge, Firefox — never cookies/history/passwords/extensions), Electron/desktop app caches (`Cache`, `Code Cache`, `GPUCache` only for Slack, Discord, Spotify, Zoom, Notion, Figma, Linear, Teams, Obsidian), app auto-updater staging caches (`*-updater`, `*.ShipIt`), macOS user diagnostic/app logs (`DiagnosticReports`, `CrashReporter`, `CoreSimulator`, `Homebrew`, `Google`, `Claude`), Apple caches requiring review (`GeoServices`, `itmstransporter`), and orphaned macOS `.savedState` folders whose app is no longer installed in Applications.
- **Containers & VMs**: Docker (`docker builder prune` when only build cache, `docker system prune` for stopped containers & images, never volumes), Podman, Colima, OrbStack, Lima, Vagrant, and Windows WSL2 `ext4.vhdx` disks.
- **Git & AI Agent Worktrees**: discovers linked worktrees (Claude Code, Codex, Devin, Cursor, Conductor, `.worktrees/`), checks live processes, uncommitted changes, unpushed commits, and recency; retirement always creates a `.decruft-rescue.bundle`, moves to Trash, and runs `git worktree prune`.
- **OS & Package Managers**: Homebrew (macOS/Linux, protecting PATH commands on `autoremove`), Debian/Ubuntu `apt`, Arch/Manjaro/Omarchy `pacman`/`paccache`/`yay`/`paru`, Fedora/RHEL `dnf`, openSUSE `zypper`, Alpine `apk`, `flatpak`, `nix`, `journalctl`, thumbnails (Linux; never runs `sudo`), Scoop/WinGet/Chocolatey/Visual Studio/CrashDumps/WSL2 (Windows).
- **AI Agents**: Claude Code, Claude desktop app, Codex, Gemini CLI, Copilot CLI, opencode, Kilo, Continue, Windsurf, Devin CLI & Desktop, Cline, Roo Code, Kilo Code (shown only, never removed).

## Safety model

Only explicitly recognized disposable local caches qualify for `safe`, such as the Go build cache and shared Xcode compiler caches. Project environments, downloaded dependencies, per-project DerivedData and package store pruning require review even when a lockfile exists. A prune estimate is an upper bound and can yield zero bytes. New item types require review by default.

On macOS, decruft checks open files and directories visible to `lsof`. A failed process check blocks cleanup of measured paths. A snapshot cannot see activity hidden by permissions or prevent a program from opening a file after the check.

On macOS, decruft checks every measured folder for APFS blocks shared with clones or snapshots. The estimate can be conservative when several selected files share blocks. The selection summary separates immediate savings from space released after emptying the Trash.

Homebrew cleanup requires review because it removes historical logs. It runs with `HOMEBREW_NO_AUTOREMOVE=1`. Removing unused dependencies requires a separate review. The JSON field `action.env` lists command-specific environment settings when present.

- **Live means hands off.** Active compilers, package managers, daemons, IDEs, emulators, loaded Ollama models, and running project processes mark items `live` — both at scan time and re-verified right before acting.
- **Used vs unused by evidence.** One workspace walk indexes every project's manifests, lockfiles, git status/tracking/recency, and pinned versions so shared caches and toolchains tell you *which* projects use them and which are orphaned.
- **Official command first, guarded folders second.** Tool-managed caches use official CLI commands; rebuildable folders are deleted when `safe` and moved to the Trash when `review`; retired worktrees always save a git rescue bundle and go to the Trash.
- **Pinned fingerprints & measured receipts.** Every item is fingerprinted and re-verified before execution; free space is measured from disk before and after.

## License

[MIT](LICENSE).
