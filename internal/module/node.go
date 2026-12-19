package module

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Node() Module {
	return Module{ID: "node", Name: "JS / TS & Node", Scan: scanNode}
}

type nodeRule struct {
	kind       string
	rel        string
	level      item.Level
	generic    bool
	ephemeral  bool
	regenerate string
	explain    string
	when       func(p *workspace.Project) bool
}

var (
	reOutputExport     = regexp.MustCompile(`output\s*:\s*["'` + "`" + `]export["'` + "`" + `]`)
	reOutputStandalone = regexp.MustCompile(`output\s*:\s*["'` + "`" + `]standalone["'` + "`" + `]`)
)

func nodeAlways(*workspace.Project) bool { return true }
func nodeDep(names ...string) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool {
		for _, n := range names {
			if p.HasDep(n) {
				return true
			}
		}
		return false
	}
}
func nodeTool(names ...string) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool {
		for _, n := range names {
			if p.UsesTool(n) {
				return true
			}
		}
		return false
	}
}
func nodeCfg(names ...string) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool { return p.HasConfig(names...) }
}
func nodeAt(rels ...string) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool {
		for _, r := range rels {
			if p.Exists(r) {
				return true
			}
		}
		return false
	}
}
func nodeAny(fs ...func(*workspace.Project) bool) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool {
		for _, f := range fs {
			if f(p) {
				return true
			}
		}
		return false
	}
}
func nodeAll(fs ...func(*workspace.Project) bool) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool {
		for _, f := range fs {
			if !f(p) {
				return false
			}
		}
		return true
	}
}
func nodeNot(f func(*workspace.Project) bool) func(*workspace.Project) bool {
	return func(p *workspace.Project) bool { return !f(p) }
}

var (
	isRemotion   = nodeAny(nodeDep("remotion", "@remotion/cli"), nodeCfg("remotion.config"))
	isNative     = nodeDep("react-native", "expo")
	isCapacitor  = nodeAny(nodeDep("@capacitor/core", "@capacitor/cli"), nodeCfg("capacitor.config"))
	isTurbo      = nodeAny(nodeTool("turbo"), nodeCfg("turbo.json", "turbo.jsonc"))
	isWrangler   = nodeAny(nodeDep("wrangler"), nodeCfg("wrangler.toml", "wrangler.json", "wrangler.jsonc"))
	isPlaywright = nodeAny(nodeTool("@playwright/test", "playwright"), nodeCfg("playwright.config"))
	isCypress    = nodeAny(nodeTool("cypress"), nodeCfg("cypress.config"))
	isVitepress  = nodeTool("vitepress")
	isHardhat    = nodeCfg("hardhat.config")
	isFoundry    = nodeCfg("foundry.toml")
	isAndroidDir = nodeAt("android/build.gradle", "android/build.gradle.kts")
)

func isNextExport(p *workspace.Project) bool {
	return (p.HasDep("next") || p.HasConfig("next.config")) && reOutputExport.MatchString(p.ConfigText("next.config"))
}

func isNextStandalone(p *workspace.Project) bool {
	return reOutputStandalone.MatchString(p.ConfigText("next.config"))
}

var nodeRules = []nodeRule{
	{kind: "node_modules", rel: "node_modules", level: item.Safe, regenerate: "{install}", when: nodeAlways,
		explain: "Installed JS/TS dependencies. Recreated from the lockfile."},
	{kind: "next", rel: ".next", level: item.Safe, ephemeral: true, regenerate: "next dev / next build", when: nodeAny(nodeDep("next"), nodeCfg("next.config")),
		explain: "Next.js build output and Turbopack caches (.next/cache, .next/dev/cache)."},
	{kind: "open-next", rel: ".open-next", level: item.Review, regenerate: "opennextjs-cloudflare build / open-next build", when: nodeDep("@opennextjs/cloudflare", "@opennextjs/aws"),
		explain: "OpenNext deployable build of a Next.js app."},
	{kind: "nuxt", rel: ".nuxt", level: item.Safe, ephemeral: true, regenerate: "nuxt dev / nuxt build", when: nodeAny(nodeDep("nuxt"), nodeCfg("nuxt.config")),
		explain: "Nuxt generated build directory."},
	{kind: "nitro", rel: ".nitro", level: item.Safe, ephemeral: true, regenerate: "nuxt dev / nitro dev", when: nodeAny(nodeDep("nuxt", "nitropack", "nitro"), nodeCfg("nuxt.config", "nitro.config")),
		explain: "Nitro dev build directory (.data storage is never touched)."},
	{kind: "nuxt-output", rel: ".output", level: item.Review, regenerate: "nuxt build / vinxi build",
		when:    nodeAny(nodeDep("nuxt", "nitropack", "nitro", "vinxi", "@solidjs/start", "@tanstack/react-start", "@tanstack/solid-start"), nodeCfg("nuxt.config", "nitro.config")),
		explain: "Nitro production bundle (Nuxt, SolidStart, TanStack Start)."},
	{kind: "sveltekit", rel: ".svelte-kit", level: item.Safe, ephemeral: true, regenerate: "svelte-kit sync / vite dev", when: nodeAny(nodeDep("@sveltejs/kit"), nodeCfg("svelte.config")),
		explain: "SvelteKit generated types and build output."},
	{kind: "astro", rel: ".astro", level: item.Review, regenerate: "astro sync / astro dev", when: nodeAny(nodeDep("astro"), nodeCfg("astro.config")),
		explain: "Astro generated types and content cache (includes dev-toolbar settings)."},
	{kind: "angular-cache", rel: ".angular/cache", level: item.Safe, ephemeral: true, regenerate: "ng build / ng serve", when: nodeCfg("angular.json"),
		explain: "Angular CLI build cache."},
	{kind: "turbo", rel: ".turbo/cache", level: item.Safe, ephemeral: true, regenerate: "the next turbo run", when: isTurbo,
		explain: "Turborepo local task cache (remote-cache link and preferences stay untouched)."},
	{kind: "nx-cache", rel: ".nx/cache", level: item.Safe, ephemeral: true, regenerate: "the next nx run", when: nodeCfg("nx.json"),
		explain: "Nx local task cache."},
	{kind: "nx-workspace-data", rel: ".nx/workspace-data", level: item.Safe, ephemeral: true, regenerate: "the next nx command", when: nodeCfg("nx.json"),
		explain: "Nx project graph and daemon data."},
	{kind: "moon-cache", rel: ".moon/cache", level: item.Safe, ephemeral: true, regenerate: "the next moon run", when: nodeAt(".moon/workspace.yml", ".moon/workspace.yaml", ".moon/workspace.pkl"),
		explain: "moon task cache and hashes."},
	{kind: "parcel-cache", rel: ".parcel-cache", level: item.Safe, ephemeral: true, regenerate: "the next parcel build", when: nodeAny(nodeDep("parcel"), nodeCfg(".parcelrc")),
		explain: "Parcel build cache."},
	{kind: "expo", rel: ".expo", level: item.Review, ephemeral: true, regenerate: "expo start", when: nodeDep("expo"),
		explain: "Expo per-machine dev state."},
	{kind: "docusaurus", rel: ".docusaurus", level: item.Safe, ephemeral: true, regenerate: "docusaurus start / build", when: nodeCfg("docusaurus.config"),
		explain: "Docusaurus generated files."},
	{kind: "vitepress-cache", rel: ".vitepress/cache", level: item.Safe, ephemeral: true, regenerate: "vitepress dev / build", when: isVitepress,
		explain: "VitePress dev-server dependency cache."},
	{kind: "vitepress-cache-docs", rel: "docs/.vitepress/cache", level: item.Safe, ephemeral: true, regenerate: "vitepress dev / build", when: isVitepress,
		explain: "VitePress dev-server dependency cache."},
	{kind: "vitepress-dist", rel: ".vitepress/dist", level: item.Review, regenerate: "vitepress build", when: isVitepress,
		explain: "VitePress static site build."},
	{kind: "vitepress-dist-docs", rel: "docs/.vitepress/dist", level: item.Review, regenerate: "vitepress build", when: isVitepress,
		explain: "VitePress static site build."},
	{kind: "react-router", rel: ".react-router", level: item.Safe, ephemeral: true, regenerate: "react-router typegen / dev", when: nodeAny(nodeDep("@react-router/dev"), nodeCfg("react-router.config")),
		explain: "React Router generated route types."},
	{kind: "vinxi", rel: ".vinxi", level: item.Safe, ephemeral: true, regenerate: "vinxi dev / build", when: nodeDep("vinxi"),
		explain: "Vinxi build cache (SolidStart, TanStack Start)."},
	{kind: "tanstack-tmp", rel: ".tanstack/tmp", level: item.Safe, ephemeral: true, regenerate: "the TanStack router generator", when: func(p *workspace.Project) bool { return p.HasDepPrefix("@tanstack/") },
		explain: "TanStack Router/Start generator scratch files."},
	{kind: "wrangler-tmp", rel: ".wrangler/tmp", level: item.Safe, ephemeral: true, regenerate: "wrangler dev", when: isWrangler,
		explain: "Wrangler build scratch (.wrangler/state local D1/KV/R2 data is never touched)."},
	{kind: "wrangler-cache", rel: ".wrangler/cache", level: item.Safe, ephemeral: true, regenerate: "wrangler dev", when: isWrangler,
		explain: "Wrangler cache (.wrangler/state local D1/KV/R2 data is never touched)."},
	{kind: "vercel-output", rel: ".vercel/output", level: item.Review, regenerate: "vercel build", when: nodeAny(nodeDep("vercel"), nodeCfg("vercel.json"), nodeAt(".vercel")),
		explain: "Prebuilt Vercel output (project link and env files stay untouched)."},
	{kind: "netlify-functions", rel: ".netlify/functions-serve", level: item.Safe, ephemeral: true, regenerate: "netlify dev", when: nodeAny(nodeTool("netlify-cli"), nodeCfg("netlify.toml")),
		explain: "Bundled Netlify Dev functions (site link and blobs stay untouched)."},
	{kind: "serverless", rel: ".serverless", level: item.Review, regenerate: "serverless package / deploy", when: nodeCfg("serverless"),
		explain: "Serverless Framework packaging output."},
	{kind: "sst-platform", rel: ".sst/platform", level: item.Safe, ephemeral: true, regenerate: "the next sst command", when: nodeCfg("sst.config"),
		explain: "SST generated platform code (.sst/stage is never touched)."},
	{kind: "sst-log", rel: ".sst/log", level: item.Safe, ephemeral: true, regenerate: "the next sst command", when: nodeCfg("sst.config"),
		explain: "SST local logs."},
	{kind: "cdk-out", rel: "cdk.out", level: item.Safe, ephemeral: true, regenerate: "cdk synth", when: nodeAll(nodeCfg("cdk.json"), nodeDep("aws-cdk-lib")),
		explain: "AWS CDK synthesized CloudFormation templates and assets."},
	{kind: "mastra-build", rel: ".mastra/.build", level: item.Safe, ephemeral: true, regenerate: "mastra dev / mastra build", when: nodeDep("mastra", "@mastra/core"),
		explain: "Mastra intermediate build files (.mastra/output is never touched)."},
	{kind: "medusa-server", rel: ".medusa/server", level: item.Review, regenerate: "medusa build", when: nodeDep("@medusajs/medusa", "@medusajs/framework"),
		explain: "Medusa production build."},
	{kind: "strapi", rel: ".strapi", level: item.Review, regenerate: "strapi develop / build", when: nodeDep("@strapi/strapi"),
		explain: "Strapi generated admin build (.tmp database is never touched)."},
	{kind: "gatsby-cache", rel: ".cache", level: item.Safe, ephemeral: true, regenerate: "gatsby develop / build", when: nodeCfg("gatsby-config"),
		explain: "Gatsby build cache."},
	{kind: "firebase", rel: ".firebase", level: item.Safe, ephemeral: true, regenerate: "the next firebase deploy", when: nodeCfg("firebase.json"),
		explain: "Firebase Hosting deploy cache."},
	{kind: "yarn-unplugged", rel: ".yarn/unplugged", level: item.Safe, regenerate: "yarn install", when: nodeCfg(".yarnrc.yml"),
		explain: "Yarn Plug'n'Play unpacked packages (.yarn/cache is never touched)."},
	{kind: "nyc-output", rel: ".nyc_output", level: item.Safe, ephemeral: true, regenerate: "the next nyc run", when: nodeTool("nyc"),
		explain: "nyc coverage raw data."},
	{kind: "coverage", rel: "coverage", level: item.Review, generic: true, ephemeral: true, regenerate: "run tests with coverage",
		when:    nodeAny(nodeTool("jest", "vitest", "nyc", "c8"), nodeCfg("vitest.config", "jest.config"), func(p *workspace.Project) bool { return p.HasDepPrefix("@vitest/coverage") }),
		explain: "Test coverage report."},
	{kind: "playwright-results", rel: "test-results", level: item.Review, generic: true, ephemeral: true, regenerate: "the next playwright test run", when: isPlaywright,
		explain: "Playwright per-test traces, screenshots and videos."},
	{kind: "playwright-blob", rel: "blob-report", level: item.Review, generic: true, ephemeral: true, regenerate: "the next playwright test run", when: isPlaywright,
		explain: "Playwright blob report."},
	{kind: "playwright-report", rel: "playwright-report", level: item.Review, generic: true, ephemeral: true, regenerate: "the next playwright test run", when: isPlaywright,
		explain: "Playwright HTML test report."},
	{kind: "cypress-videos", rel: "cypress/videos", level: item.Review, ephemeral: true, regenerate: "the next cypress run", when: isCypress,
		explain: "Cypress run videos."},
	{kind: "cypress-screenshots", rel: "cypress/screenshots", level: item.Review, ephemeral: true, regenerate: "the next cypress run", when: isCypress,
		explain: "Cypress failure screenshots."},
	{kind: "cypress-downloads", rel: "cypress/downloads", level: item.Safe, ephemeral: true, regenerate: "the next cypress run", when: isCypress,
		explain: "Cypress test downloads."},
	{kind: "storybook-static", rel: "storybook-static", level: item.Review, generic: true, regenerate: "storybook build", when: nodeAny(nodeTool("storybook"), nodeCfg(".storybook")),
		explain: "Static Storybook build."},
	{kind: "rn-pods", rel: "ios/Pods", level: item.Review, generic: true, regenerate: "pod install", when: nodeAll(isNative, nodeAt("ios/Podfile")),
		explain: "CocoaPods dependencies for the iOS app."},
	{kind: "rn-ios-build", rel: "ios/build", level: item.Safe, regenerate: "the next iOS build", when: nodeAll(isNative, nodeAt("ios/Podfile")),
		explain: "Xcode build output for the iOS app."},
	{kind: "rn-vendor-bundle", rel: "vendor/bundle", level: item.Safe, regenerate: "bundle install", when: nodeAll(isNative, nodeAt("Gemfile")),
		explain: "Bundler Ruby gems for the iOS build."},
	{kind: "capacitor-pods", rel: "ios/App/Pods", level: item.Review, generic: true, regenerate: "npx cap sync ios", when: nodeAll(isCapacitor, nodeAt("ios/App/Podfile")),
		explain: "CocoaPods dependencies for the Capacitor iOS app."},
	{kind: "capacitor-ios-build", rel: "ios/App/build", level: item.Safe, regenerate: "the next iOS build", when: nodeAll(isCapacitor, nodeAt("ios/App/Podfile")),
		explain: "Xcode build output for the Capacitor iOS app."},
	{kind: "capacitor-derived-data", rel: "ios/DerivedData", level: item.Safe, regenerate: "the next iOS build", when: nodeAll(isCapacitor, nodeAt("ios/App")),
		explain: "Xcode DerivedData next to the Capacitor iOS app."},
	{kind: "rn-android-build", rel: "android/app/build", level: item.Safe, regenerate: "the next Android build", when: nodeAll(isNative, isAndroidDir),
		explain: "Gradle build output for the Android app."},
	{kind: "capacitor-android-build", rel: "android/app/build/intermediates", level: item.Review, regenerate: "the next Android build", when: nodeAll(isCapacitor, isAndroidDir),
		explain: "Gradle intermediate build files for the Capacitor Android app."},
	{kind: "android-root-build", rel: "android/build", level: item.Safe, regenerate: "the next Android build", when: nodeAll(nodeAny(isNative, isCapacitor), isAndroidDir),
		explain: "Gradle root build output for the Android app."},
	{kind: "rn-android-cxx", rel: "android/app/.cxx", level: item.Safe, regenerate: "the next Android build", when: nodeAll(isNative, isAndroidDir),
		explain: "Native C++/CMake build output for the Android app."},
	{kind: "rn-android-gradle", rel: "android/.gradle", level: item.Safe, ephemeral: true, regenerate: "the next Gradle run", when: nodeAll(nodeAny(isNative, isCapacitor), isAndroidDir),
		explain: "Gradle project cache for the Android app."},
	{kind: "tauri-target", rel: "src-tauri/target", level: item.Review, regenerate: "tauri dev / tauri build", when: nodeAll(nodeTool("@tauri-apps/cli"), nodeAt("src-tauri/Cargo.toml")),
		explain: "Rust build output for the Tauri app."},
	{kind: "hardhat-cache", rel: "cache", level: item.Safe, generic: true, ephemeral: true, regenerate: "hardhat compile", when: nodeAll(isHardhat, nodeNot(isFoundry)),
		explain: "Hardhat compilation cache."},
	{kind: "hardhat-artifacts", rel: "artifacts", level: item.Review, generic: true, regenerate: "hardhat compile", when: nodeAll(isHardhat, nodeNot(isFoundry)),
		explain: "Hardhat compiled contracts (ignition/deployments is never touched)."},
	{kind: "dist", rel: "dist", level: item.Review, generic: true, regenerate: "your build script",
		when: nodeAny(nodeDep("vite", "astro", "parcel", "tsup", "tsdown", "electron-builder", "@angular/core", "rollup", "webpack", "expo",
			"@rsbuild/core", "@rspack/cli", "@rspack/core", "@rslib/core"),
			nodeCfg("vite.config", "astro.config", "angular.json", "electron-builder", "rsbuild.config", "rspack.config", "rslib.config", "tsdown.config", "tsup.config")),
		explain: "Build output. Rebuildable, but may be what you publish or deploy."},
	{kind: "build", rel: "build", level: item.Review, generic: true, regenerate: "your build script",
		when:    nodeAny(nodeDep("react-scripts", "@docusaurus/core", "@react-router/dev", "@remix-run/dev", "@sveltejs/adapter-static", "@sveltejs/adapter-node"), nodeCfg("docusaurus.config", "react-router.config", "remix.config")),
		explain: "Build output. Rebuildable, but may be what you publish or deploy."},
	{kind: "eleventy-site", rel: "_site", level: item.Review, generic: true, regenerate: "eleventy", when: nodeAny(nodeDep("@11ty/eleventy"), nodeCfg("eleventy.config", ".eleventy")),
		explain: "Eleventy generated static site."},
	{kind: "out", rel: "out", level: item.Review, generic: true, regenerate: "next build (static export) / electron-forge / electron-vite",
		when:    nodeAll(nodeNot(isRemotion), nodeNot(isFoundry), nodeAny(isNextExport, nodeCfg("forge.config"), nodeDep("@electron-forge/cli", "electron-vite"))),
		explain: "Static export or packaged app output."},
	{kind: "remotion-out", rel: "out", level: item.Protected, generic: true, regenerate: "re-render the video", when: isRemotion,
		explain: "Remotion render output: your videos, not a cache. decruft never removes it."},
}

var nodeGlobalKinds = map[string]bool{
	"pnpm-store": true, "pnpm-old-store": true, "pnpm-meta-cache": true, "npm-cache": true, "npx-cache": true, "yarn-cache": true,
	"bun-cache": true, "deno-cache": true, "node-gyp-headers": true, "corepack-cache": true, "node-runtime": true,
	"react-native-cache": true, "firebase-cache": true, "prisma-cache": true, "swc-cache": true,
	"electron-cache": true, "chrome-devtools-mcp-cache": true, "pkg-cache": true, "biome-cache": true,
}

var rePnpmStoreVer = regexp.MustCompile(`^v([0-9]+)$`)

func scanNode(ctx context.Context, env *Env) Result {
	var r Result
	now := env.Clock()
	var mu sync.Mutex
	var wg sync.WaitGroup
	if env.CheckKind == "" || nodeGlobalKinds[env.CheckKind] {
		wg.Add(1)
		go func() {
			defer wg.Done()
			its := scanNodeGlobals(ctx, env)
			if len(its) > 0 {
				mu.Lock()
				r.Items = append(r.Items, its...)
				mu.Unlock()
			}
		}()
	}
	if env.Workspace != nil && (env.CheckKind == "" || !nodeGlobalKinds[env.CheckKind]) {
		sem := make(chan struct{}, 6)
		for _, p := range env.Workspace.Projects {
			if !p.HasEco(workspace.EcoNode) || env.Workspace.InsideWorktree(p.Path) {
				continue
			}
			wg.Add(1)
			sem <- struct{}{}
			go func(proj *workspace.Project) {
				defer func() { <-sem; wg.Done() }()
				its := scanNodeProject(ctx, env, proj, now)
				if len(its) > 0 {
					mu.Lock()
					r.Items = append(r.Items, its...)
					mu.Unlock()
				}
			}(p)
		}
	}
	wg.Wait()
	return r
}

func scanNodeProject(ctx context.Context, env *Env, p *workspace.Project, now time.Time) []item.Item {
	var out []item.Item
	activeProcs := env.ProcsInside(p.Path)
	installCmd := nodeInstallCmd(p)

	for _, rule := range nodeRules {
		dir := filepath.Join(p.Path, filepath.FromSlash(rule.rel))
		if env.CheckPath != "" && dir != env.CheckPath && !(rule.kind == "node_modules" && env.CheckPath == filepath.Join(dir, ".cache", "webpack")) {
			continue
		}
		if !isDir(dir) || !rule.when(p) {
			continue
		}
		regen := strings.ReplaceAll(rule.regenerate, "{install}", installCmd)
		it, measured, ok := buildMeasured(env, spec{
			source: "node", category: item.Node, kind: rule.kind,
			name: p.Name + " · " + rule.rel, path: dir,
			level: rule.level, explain: rule.explain, regen: regen,
		})
		if !ok {
			continue
		}
		if rule.kind == "remotion-out" {
			it.Action = item.Action{Kind: item.None, How: "decruft never removes Remotion video renders"}
			it.Add("user_output", item.Protected, "Remotion render output: your videos, not a cache")
			out = append(out, it)
			continue
		}
		if rule.generic && p.InGit && env.Workspace.IsGitTracked(ctx, p.GitRoot, dir) {
			it.Action = item.Action{Kind: item.None, How: "tracked in git; remove with git rm if intentional"}
			it.Add("git_tracked", item.Protected, "contains git-tracked files")
			out = append(out, it)
			continue
		}
		if rule.generic && !p.InGit {
			it.Action = item.Action{Kind: item.None, How: "generic build folder outside git; verify manually"}
			it.Add("outside_git", item.Protected, "generic folder name outside a git repository")
			out = append(out, it)
			continue
		}
		if rule.kind == "next" && isNextStandalone(p) {
			it.Add("standalone_output", item.Review, "next.config uses output: 'standalone'; .next may be your deployable server")
		}
		if rule.kind == "node_modules" {
			if !p.HasLockfile {
				it.Add("no_lockfile", item.Review, "no lockfile found; reinstalling may resolve different package versions")
			}
			if !p.LockfileTime.IsZero() && measured.Newest.After(p.LockfileTime.Add(5*time.Minute)) {
				it.Add("post_install_edits", item.Review, "files changed after the last install ("+measured.Newest.Format("2006-01-02")+"); local patches would be lost")
			}
		}
		if !rule.ephemeral && p.ActiveWithin(7*24*time.Hour, now) {
			it.Add("recent_project", item.Review, "project changed in the last 7 days")
		}
		if len(activeProcs) > 0 {
			it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(activeProcs, 2)+")")
		}
		if rule.kind == "node_modules" && it.Level == item.Review {
			out = append(out, webpackCache(ctx, env, p, &it)...)
		}
		out = append(out, it)
	}
	return out
}

func webpackCache(ctx context.Context, env *Env, p *workspace.Project, parent *item.Item) []item.Item {
	base := filepath.Join(parent.Path, ".cache")
	path := filepath.Join(base, "webpack")
	if !isDir(base) || !isDir(path) {
		return nil
	}
	cache, ok := build(env, spec{
		source: "node", category: item.Node, kind: "webpack-cache",
		name: p.Name + " · Webpack cache", path: path, level: item.Review, regrows: true,
		explain: "Webpack packs under node_modules. Keeps dependencies and rendered videos.",
		regen:   "the next Webpack build, if the project still uses it",
	}, identity(parent.Path))
	if !ok {
		return nil
	}
	if !p.InGit || env.Workspace.IsGitTracked(ctx, p.GitRoot, path) {
		cache.Add("git_tracked", item.Protected, "Git could not confirm that the cache is untracked.")
	}
	if !webpackPacks(path) {
		cache.Add("unexpected_content", item.Protected, "Could not verify every Webpack cache pack.")
	}
	if env.IsRunning("remotion", "webpack") {
		cache.Add("bundler_running", item.Live, "Remotion or Webpack is running.")
	}
	return separateCaches(parent, []item.Item{cache}, "Keep the installed dependencies and any local changes.")
}

var packFile = regexp.MustCompile(`^(index|[0-9]+)\.pack(\.old)?$`)

func webpackPacks(root string) bool {
	found := false
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			return nil
		}
		if !e.Type().IsRegular() || !packFile.MatchString(e.Name()) {
			return fs.ErrInvalid
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		var magic [4]byte
		_, err = io.ReadFull(f, magic[:])
		f.Close()
		if err != nil || string(magic[:]) != "wpc\x01" {
			return fs.ErrInvalid
		}
		if e.Name() == "index.pack" {
			found = true
		}
		return nil
	})
	return err == nil && found
}

func nodeInstallCmd(p *workspace.Project) string {
	switch {
	case p.Entries["pnpm-lock.yaml"] || strings.HasPrefix(p.PackageManager, "pnpm"):
		return "pnpm install"
	case p.Entries["yarn.lock"] || strings.HasPrefix(p.PackageManager, "yarn"):
		return "yarn install"
	case p.Entries["bun.lock"] || p.Entries["bun.lockb"] || strings.HasPrefix(p.PackageManager, "bun"):
		return "bun install"
	}
	return "npm ci / npm install"
}

func scanNodeGlobals(ctx context.Context, env *Env) []item.Item {
	var out []item.Item

	if pnpm, err := env.LookPath("pnpm"); err == nil {
		if b, err := env.Output(ctx, nil, pnpm, "store", "path"); err == nil {
			if dir := firstLine(b); dir != "" {
				pnpmProcs := env.AnyRunning("pnpm")
				if isDir(dir) {
					if it, ok := build(env, spec{
						source: "node", category: item.Node, kind: "pnpm-store", name: "pnpm store", path: dir,
						argv: []string{pnpm, "store", "prune"}, upTo: true,
						explain: "Content-addressable package store shared across pnpm projects. prune removes only unreferenced packages.",
						regen:   "pnpm install (network)", regrows: true,
					}); ok {
						if len(pnpmProcs) > 0 {
							it.Add("pnpm_running", item.Live, "pnpm is running ("+procs.FormatList(pnpmProcs, 2)+")")
						}
						out = append(out, it)
					}
				}
				activeBase := filepath.Base(dir)
				if am := rePnpmStoreVer.FindStringSubmatch(activeBase); am != nil {
					activeVer, _ := strconv.Atoi(am[1])
					cleanActive := filepath.Clean(dir)
					for _, sub := range subdirs(filepath.Dir(dir)) {
						if filepath.Clean(sub) == cleanActive {
							continue
						}
						subBase := filepath.Base(sub)
						sm := rePnpmStoreVer.FindStringSubmatch(subBase)
						if sm == nil {
							continue
						}
						if subVer, _ := strconv.Atoi(sm[1]); subVer >= activeVer {
							continue
						}
						if it, ok := build(env, spec{
							source: "node", category: item.Node, kind: "pnpm-old-store",
							name: "pnpm old store (" + subBase + ")", path: sub, level: item.Safe,
							explain: "Older pnpm store version superseded by the active store.",
							regen:   "pnpm install (network)",
						}); ok {
							it.Note = joinNote(it.Note, "older pnpm store version superseded by the active store ("+activeBase+")")
							if len(pnpmProcs) > 0 {
								it.Add("pnpm_running", item.Live, "pnpm is running ("+procs.FormatList(pnpmProcs, 2)+")")
							}
							out = append(out, it)
						}
					}
				}
			}
		}
	}

	var npmCache string
	if npm, err := env.LookPath("npm"); err == nil {
		if b, err := env.Output(ctx, nil, npm, "config", "get", "cache"); err == nil {
			npmCache = firstLine(b)
		}
		if npmCache == "" {
			npmCache = filepath.Join(env.Home, ".npm")
		}
		if isDir(npmCache) {
			if cacache := filepath.Join(npmCache, "_cacache"); isDir(cacache) {
				if it, ok := build(env, spec{
					source: "node", category: item.Node, kind: "npm-cache", name: "npm cache", path: cacache,
					argv:    []string{npm, "cache", "clean", "--force"},
					explain: "Downloaded tarballs and HTTP cache kept by npm.",
					regen:   "npm install (network)", regrows: true,
				}); ok {
					if ps := env.AnyRunning("npm"); len(ps) > 0 {
						it.Add("npm_running", item.Live, "npm is running ("+procs.FormatList(ps, 2)+")")
					}
					out = append(out, it)
				}
			}
			for _, npxDir := range subdirs(filepath.Join(npmCache, "_npx")) {
				label := npxPackageLabel(npxDir)
				if it, ok := build(env, spec{
					source: "node", category: item.Node, kind: "npx-cache", name: "npx " + label, path: npxDir,
					explain: "One-off CLI package downloaded by npx.",
					regen:   "the next npx run (network)",
				}); ok {
					if ps := env.ProcsInside(npxDir); len(ps) > 0 {
						it.Add("npx_running", item.Live, "npx package is running ("+procs.FormatList(ps, 2)+")")
					}
					out = append(out, it)
				}
			}
		}
	}

	if yarn, err := env.LookPath("yarn"); err == nil {
		if b, err := env.Output(ctx, nil, yarn, "cache", "dir"); err == nil {
			if dir := firstLine(b); dir != "" && isDir(dir) {
				if it, ok := build(env, spec{
					source: "node", category: item.Node, kind: "yarn-cache", name: "Yarn cache", path: dir,
					argv:    []string{yarn, "cache", "clean"},
					explain: "Downloaded packages cached by Yarn.",
					regen:   "yarn install (network)", regrows: true,
				}); ok {
					if ps := env.AnyRunning("yarn"); len(ps) > 0 {
						it.Add("yarn_running", item.Live, "yarn is running ("+procs.FormatList(ps, 2)+")")
					}
					out = append(out, it)
				}
			}
		}
	}

	bunCache := filepath.Join(env.Home, ".bun", "install", "cache")
	if isDir(bunCache) {
		if it, ok := build(env, spec{
			source: "node", category: item.Node, kind: "bun-cache", name: "Bun package cache", path: bunCache,
			explain: "Global module cache used by bun install.",
			regen:   "bun install (network)", regrows: true,
		}); ok {
			if ps := env.AnyRunning("bun"); len(ps) > 0 {
				it.Add("bun_running", item.Live, "bun is running ("+procs.FormatList(ps, 2)+")")
			}
			out = append(out, it)
		}
	}

	if deno, err := env.LookPath("deno"); err == nil {
		if b, err := env.Output(ctx, nil, deno, "info", "--json"); err == nil {
			var info struct {
				DenoDir string `json:"denoDir"`
			}
			if json.Unmarshal(b, &info) == nil && info.DenoDir != "" && isDir(info.DenoDir) {
				if it, ok := build(env, spec{
					source: "node", category: item.Node, kind: "deno-cache", name: "Deno cache", path: info.DenoDir,
					explain: "Cached remote modules, npm packages and V8 bytecode compiled by Deno.",
					regen:   "deno cache / next deno run (network)", regrows: true,
				}); ok {
					if ps := env.AnyRunning("deno"); len(ps) > 0 {
						it.Add("deno_running", item.Live, "deno is running ("+procs.FormatList(ps, 2)+")")
					}
					out = append(out, it)
				}
			}
		}
	}

	gypBase := userCacheDir(env, "node-gyp")
	if env.OS == "windows" {
		gypBase = filepath.Join(userCacheDir(env, "node-gyp"), "Cache")
	}
	for _, verDir := range subdirs(gypBase) {
		if it, ok := build(env, spec{
			source: "node", category: item.Node, kind: "node-gyp-headers", name: "node-gyp headers for Node " + filepath.Base(verDir), path: verDir,
			explain: "C/C++ headers downloaded to build native Node addons.",
			regen:   "re-downloaded automatically by node-gyp",
		}); ok {
			out = append(out, it)
		}
	}

	if cp := userCacheDir(env, "node", "corepack"); isDir(cp) {
		if it, ok := build(env, spec{
			source: "node", category: item.Node, kind: "corepack-cache", name: "Corepack cache", path: cp,
			explain: "Cached Yarn and pnpm package manager shims downloaded by Corepack.",
			regen:   "re-downloaded on next corepack invocation",
		}); ok {
			out = append(out, it)
		}
	}

	for _, extra := range []struct {
		dir, kind, name, procName, explain, regen string
	}{
		{userCacheDir(env, "pnpm"), "pnpm-meta-cache", "pnpm metadata cache", "pnpm", "Registry metadata and dlx cache kept by pnpm.", "pnpm install (network)"},
		{userCacheDir(env, "ReactNative"), "react-native-cache", "React Native cache", "metro", "Hermes/codegen/packager cache kept by React Native.", "the next React Native build"},
		{filepath.Join(env.Home, ".cache", "firebase"), "firebase-cache", "Firebase CLI & emulator cache", "firebase", "Downloaded Firebase emulators and CLI binaries.", "firebase emulators:start (network)"},
		{filepath.Join(env.Home, ".cache", "prisma"), "prisma-cache", "Prisma engines cache", "prisma", "Downloaded Prisma query and migration engine binaries.", "prisma generate (network)"},
		{filepath.Join(env.Home, ".cache", "chrome-devtools-mcp"), "chrome-devtools-mcp-cache", "Chrome DevTools MCP cache", "chrome-devtools-mcp", "Browser profile and binary cache for chrome-devtools-mcp.", "recreated on next MCP session"},
		{filepath.Join(env.Home, ".cache", "pkg"), "pkg-cache", "Vercel pkg binary cache", "pkg", "Prebuilt Node.js base binaries downloaded by pkg.", "pkg build (network)"},
		{userCacheDir(env, "electron"), "electron-cache", "Electron binary cache", "Electron", "Downloaded Electron runtime zips cached locally.", "electron install (network)"},
		{userCacheDir(env, "dev.biomejs.biome"), "biome-cache", "Biome linter cache", "biome", "Daemon logs and cache files for Biome.", "the next biome run"},
	} {
		if !isDir(extra.dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "node", category: item.Node, kind: extra.kind, name: extra.name, path: extra.dir,
			explain: extra.explain, regen: extra.regen, regrows: true,
		}); ok {
			if ps := env.AnyRunning(extra.procName); len(ps) > 0 {
				it.Add(extra.procName+"_running", item.Live, extra.procName+" is running ("+procs.FormatList(ps, 2)+")")
			}
			out = append(out, it)
		}
	}
	if matches, _ := filepath.Glob(userCacheDir(env, "swc-native-*")); len(matches) > 0 {
		for _, m := range matches {
			if !isDir(m) {
				continue
			}
			if it, ok := build(env, spec{
				source: "node", category: item.Node, kind: "swc-cache", name: "SWC compiler cache", path: m,
				explain: "Native SWC bytecode and transform cache.",
				regen:   "the next Next.js / SWC build", regrows: true,
			}); ok {
				out = append(out, it)
			}
		}
	}

	out = append(out, scanNodeVersions(ctx, env)...)
	return out
}

func scanNodeVersions(ctx context.Context, env *Env) []item.Item {
	var activeVer string
	if nodeBin, err := env.LookPath("node"); err == nil {
		if b, err := env.Output(ctx, nil, nodeBin, "-v"); err == nil {
			activeVer = strings.TrimPrefix(firstLine(b), "v")
		}
	}
	var out []item.Item
	nvmDir := env.Getenv("NVM_DIR")
	if nvmDir == "" {
		nvmDir = filepath.Join(env.Home, ".nvm")
	}
	for _, base := range []struct {
		manager, dir string
	}{
		{"nvm", filepath.Join(nvmDir, "versions", "node")},
		{"fnm", filepath.Join(userDataDir(env, "fnm"), "node-versions")},
	} {
		for _, verDir := range subdirs(base.dir) {
			ver := strings.TrimPrefix(filepath.Base(verDir), "v")
			it, ok := build(env, spec{
				source: "node", category: item.Node, kind: "node-runtime", name: "Node " + ver + " (" + base.manager + ")", path: verDir,
				level: item.Review, explain: "Installed Node.js runtime managed by " + base.manager + ".",
				regen: base.manager + " install " + ver,
			})
			if !ok {
				continue
			}
			if activeVer != "" && ver == activeVer {
				it.Action = item.Action{Kind: item.None, How: "active Node version on PATH"}
				it.Add("active_runtime", item.Protected, "currently active Node version on PATH")
			} else if users := matchNodeVersionUsers(env.Workspace, ver); len(users) > 0 {
				it.Add("used_by_projects", item.Review, "pinned by "+list(users, 4))
			} else {
				it.Add("unused_runtime", item.Review, "not active on PATH and not pinned by any scanned project")
			}
			if ps := env.ProcsInside(verDir); len(ps) > 0 {
				it.Add("runtime_live", item.Live, "in use by "+procs.FormatList(ps, 2))
			}
			out = append(out, it)
		}
	}
	return out
}

func matchNodeVersionUsers(idx *workspace.Index, ver string) []string {
	if idx == nil {
		return nil
	}
	major := strings.SplitN(ver, ".", 2)[0]
	seen := map[string]bool{}
	var out []string
	for pinned, projs := range idx.NodeVersions {
		pmaj := strings.SplitN(strings.TrimPrefix(pinned, "v"), ".", 2)[0]
		if pinned == ver || pmaj == major {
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

func npxPackageLabel(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return filepath.Base(dir)
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if json.Unmarshal(b, &pkg) == nil {
		for name, ver := range pkg.Dependencies {
			if ver != "" {
				return name + "@" + ver
			}
			return name
		}
	}
	return filepath.Base(dir)
}

func userDataDir(env *Env, parts ...string) string {
	var base string
	switch env.OS {
	case "darwin":
		base = filepath.Join(env.Home, "Library", "Application Support")
	case "windows":
		base = env.Getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(env.Home, "AppData", "Local")
		}
	default:
		base = env.Getenv("XDG_DATA_HOME")
		if base == "" {
			base = filepath.Join(env.Home, ".local", "share")
		}
	}
	return filepath.Join(append([]string{base}, parts...)...)
}
