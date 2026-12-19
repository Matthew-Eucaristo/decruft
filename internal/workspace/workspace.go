package workspace

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/pathx"
)

type Ecosystem string

const (
	EcoNode    Ecosystem = "node"
	EcoRust    Ecosystem = "rust"
	EcoGo      Ecosystem = "go"
	EcoPython  Ecosystem = "python"
	EcoFlutter Ecosystem = "flutter"
	EcoDart    Ecosystem = "dart"
	EcoGradle  Ecosystem = "gradle"
	EcoMaven   Ecosystem = "maven"
	EcoSbt     Ecosystem = "sbt"
	EcoDotNet  Ecosystem = "dotnet"
	EcoPHP     Ecosystem = "php"
	EcoRuby    Ecosystem = "ruby"
	EcoSwift   Ecosystem = "swift"
	EcoCMake   Ecosystem = "cmake"
	EcoZig     Ecosystem = "zig"
	EcoBazel   Ecosystem = "bazel"
	EcoElixir  Ecosystem = "elixir"
	EcoGodot   Ecosystem = "godot"
	EcoUnity   Ecosystem = "unity"
	EcoDeno    Ecosystem = "deno"
	EcoBun     Ecosystem = "bun"
)

type Project struct {
	Name       string
	Path       string
	RealPath   string
	GitRoot    string
	InGit      bool
	IsWorktree bool
	ParentRepo string
	WorktreeOf string
	Branch     string
	AgentOwner string

	Ecosystems map[Ecosystem]bool
	Entries    map[string]bool
	Dirs       map[string]bool

	PackageName     string
	PackageManager  string
	NodeDeps        map[string]bool
	WorkspaceRoot   *Project
	HasLockfile     bool
	LockfileTime    time.Time
	LastActive      time.Time
	LastActiveLabel string
}

func (p *Project) HasEco(e Ecosystem) bool {
	return p.Ecosystems != nil && p.Ecosystems[e]
}

func (p *Project) HasDep(name string) bool {
	return p.NodeDeps != nil && p.NodeDeps[name]
}

func (p *Project) HasDepPrefix(prefix string) bool {
	for d := range p.NodeDeps {
		if strings.HasPrefix(d, prefix) {
			return true
		}
	}
	return false
}

func (p *Project) UsesTool(name string) bool {
	if p.HasDep(name) {
		return true
	}
	if p.WorkspaceRoot != nil && p.WorkspaceRoot.HasDep(name) {
		return true
	}
	return false
}

func (p *Project) HasConfig(prefixes ...string) bool {
	for _, pref := range prefixes {
		for e := range p.Entries {
			if e == pref || strings.HasPrefix(e, pref+".") {
				return true
			}
		}
	}
	return false
}

func (p *Project) ConfigText(prefix string) string {
	for e := range p.Entries {
		if e == prefix || strings.HasPrefix(e, prefix+".") {
			if s, err := readSmall(filepath.Join(p.Path, e)); err == nil {
				return s
			}
		}
	}
	return ""
}

func (p *Project) Exists(rel string) bool {
	_, err := os.Lstat(filepath.Join(p.Path, filepath.FromSlash(rel)))
	return err == nil
}

func (p *Project) ActiveWithin(d time.Duration, now time.Time) bool {
	if p.LastActive.IsZero() {
		return false
	}
	return now.Sub(p.LastActive) <= d
}

type Index struct {
	Roots     []string
	Projects  []*Project
	Worktrees []*Worktree

	GradleVersions  map[string][]string
	NDKVersions     map[string][]string
	NodeVersions    map[string][]string
	RustToolchains  map[string][]string
	FlutterVersions map[string][]string
	PythonVersions  map[string][]string
	GoVersions      map[string][]string
	RubyVersions    map[string][]string

	UsesPlaywright []string
	UsesPuppeteer  []string
	UsesCypress    []string
}

func DefaultRoots(home string, explicit []string) []string {
	if len(explicit) > 0 {
		var out []string
		for _, r := range explicit {
			if isDir(r) {
				out = append(out, filepath.Clean(r))
			}
		}
		return out
	}
	if home == "" {
		return nil
	}
	if d := filepath.Join(home, "dev"); isDir(d) {
		return []string{d}
	}
	var out []string
	for _, cand := range []string{"Projects", "projects", "Code", "code", "src", "workspace", "repos"} {
		if d := filepath.Join(home, cand); isDir(d) {
			out = append(out, d)
		}
	}
	return out
}

func Scan(ctx context.Context, home string, roots []string, flutterDefaultNDK string) *Index {
	idx := &Index{
		Roots:           DefaultRoots(home, roots),
		GradleVersions:  map[string][]string{},
		NDKVersions:     map[string][]string{},
		NodeVersions:    map[string][]string{},
		RustToolchains:  map[string][]string{},
		FlutterVersions: map[string][]string{},
		PythonVersions:  map[string][]string{},
		GoVersions:      map[string][]string{},
		RubyVersions:    map[string][]string{},
	}
	if len(idx.Roots) == 0 {
		return idx
	}

	seenReal := map[string]bool{}
	var gitDirs []string
	var worktreePaths []string
	wsRoots := map[string]*Project{}

	for _, root := range idx.Roots {
		if ctx.Err() != nil {
			break
		}
		walkRoot(ctx, root, 7, func(dir string, entries []fs.DirEntry) {
			entryMap := make(map[string]bool, len(entries))
			dirMap := make(map[string]bool)
			for _, e := range entries {
				name := e.Name()
				entryMap[name] = true
				if e.IsDir() {
					dirMap[name] = true
				}
			}

			isGitDir := dirMap[".git"]
			isGitFile := entryMap[".git"] && !dirMap[".git"]
			if isGitDir {
				gitDirs = append(gitDirs, dir)
			}
			if isGitFile {
				worktreePaths = append(worktreePaths, dir)
			}

			ecos := detectEcosystems(dir, entryMap, dirMap)
			if len(ecos) == 0 && !isGitFile {
				return
			}
			if len(ecos) == 1 && ecos[EcoGradle] && hasAncestorGradle(dir, root) {
				return
			}

			real := pathx.Real(dir)
			if seenReal[real] {
				return
			}
			var newest time.Time
			for _, e := range entries {
				name := e.Name()
				if e.IsDir() || (strings.HasPrefix(name, ".") && name != ".env" && name != ".nvmrc") {
					continue
				}
				if fi, err := e.Info(); err == nil && !fi.IsDir() && fi.ModTime().After(newest) {
					newest = fi.ModTime()
				}
			}
			seenReal[real] = true
			p := &Project{
				Name:       filepath.Base(dir),
				Path:       dir,
				RealPath:   real,
				Ecosystems: ecos,
				Entries:    entryMap,
				Dirs:       dirMap,
				LastActive: newest,
			}
			if isGitDir {
				p.GitRoot = dir
				p.InGit = true
			} else if isGitFile {
				p.GitRoot = dir
				p.InGit = true
				p.IsWorktree = true
			}

			for parent := filepath.Dir(dir); len(parent) >= len(root); parent = filepath.Dir(parent) {
				if p.GitRoot == "" {
					if _, err := os.Lstat(filepath.Join(parent, ".git")); err == nil {
						p.GitRoot = parent
						p.InGit = true
					}
				}
				if p.WorkspaceRoot == nil {
					if wr, ok := wsRoots[pathx.Real(parent)]; ok {
						p.WorkspaceRoot = wr
					}
				}
				if parent == filepath.Dir(parent) {
					break
				}
			}

			enrichProject(p, idx, flutterDefaultNDK)
			if p.HasEco(EcoNode) && isJSWorkspaceRoot(p) {
				wsRoots[real] = p
			}
			idx.Projects = append(idx.Projects, p)
		})
	}

	var git sync.WaitGroup
	git.Go(func() { enrichGitRecency(ctx, idx.Projects) })
	idx.Worktrees = inspectWorktrees(ctx, worktreePaths, gitDirs)
	idx.sortMaps()
	git.Wait()
	return idx
}

func (idx *Index) addVersion(m map[string][]string, ver, proj string) {
	ver = strings.TrimSpace(ver)
	if ver == "" || proj == "" {
		return
	}
	if !slices.Contains(m[ver], proj) {
		m[ver] = append(m[ver], proj)
	}
}

func (idx *Index) InsideWorktree(path string) bool {
	if idx == nil || len(idx.Worktrees) == 0 || path == "" {
		return false
	}
	real := pathx.Real(path)
	for _, wt := range idx.Worktrees {
		if wt.RealPath != "" && pathx.SameOrWithin(wt.RealPath, real) {
			return true
		}
	}
	return false
}

func (idx *Index) sortMaps() {
	for _, m := range []map[string][]string{
		idx.GradleVersions, idx.NDKVersions, idx.NodeVersions,
		idx.RustToolchains, idx.FlutterVersions, idx.PythonVersions,
		idx.GoVersions, idx.RubyVersions,
	} {
		for k := range m {
			slices.Sort(m[k])
		}
	}
	slices.Sort(idx.UsesPlaywright)
	slices.Sort(idx.UsesPuppeteer)
	slices.Sort(idx.UsesCypress)
}

func detectEcosystems(dir string, entries, dirs map[string]bool) map[Ecosystem]bool {
	ecos := map[Ecosystem]bool{}
	if entries["package.json"] {
		ecos[EcoNode] = true
	}
	if entries["deno.json"] || entries["deno.jsonc"] {
		ecos[EcoDeno] = true
	}
	if entries["bun.lock"] || entries["bun.lockb"] || entries["bunfig.toml"] {
		ecos[EcoBun] = true
	}
	if entries["Cargo.toml"] {
		ecos[EcoRust] = true
	}
	if entries["go.mod"] {
		ecos[EcoGo] = true
	}
	if entries["pyproject.toml"] || entries["requirements.txt"] || entries["Pipfile"] || entries["setup.py"] || entries["setup.cfg"] || entries["environment.yml"] {
		ecos[EcoPython] = true
	}
	if entries["pubspec.yaml"] {
		if s, err := readSmall(filepath.Join(dir, "pubspec.yaml")); err == nil && strings.Contains(s, "flutter:") {
			ecos[EcoFlutter] = true
		} else {
			ecos[EcoDart] = true
		}
	}
	if entries["settings.gradle"] || entries["settings.gradle.kts"] || entries["build.gradle"] || entries["build.gradle.kts"] {
		ecos[EcoGradle] = true
	}
	if dirs["android"] && (isFile(filepath.Join(dir, "android", "settings.gradle")) || isFile(filepath.Join(dir, "android", "settings.gradle.kts")) || isFile(filepath.Join(dir, "android", "build.gradle")) || isFile(filepath.Join(dir, "android", "build.gradle.kts"))) {
		ecos[EcoGradle] = true
	}
	if entries["pom.xml"] {
		ecos[EcoMaven] = true
	}
	if entries["build.sbt"] {
		ecos[EcoSbt] = true
	}
	if entries["composer.json"] {
		ecos[EcoPHP] = true
	}
	if entries["Gemfile"] {
		ecos[EcoRuby] = true
	}
	if entries["Package.swift"] || entries["Podfile"] {
		ecos[EcoSwift] = true
	}
	if entries["CMakeLists.txt"] {
		ecos[EcoCMake] = true
	}
	if entries["build.zig"] {
		ecos[EcoZig] = true
	}
	if entries["MODULE.bazel"] || entries["WORKSPACE"] || entries["WORKSPACE.bazel"] {
		ecos[EcoBazel] = true
	}
	if entries["mix.exs"] {
		ecos[EcoElixir] = true
	}
	if entries["project.godot"] {
		ecos[EcoGodot] = true
	}
	if dirs["Assets"] && dirs["ProjectSettings"] {
		ecos[EcoUnity] = true
	}
	for name := range entries {
		if strings.HasSuffix(name, ".csproj") || strings.HasSuffix(name, ".fsproj") || strings.HasSuffix(name, ".vbproj") || strings.HasSuffix(name, ".sln") {
			ecos[EcoDotNet] = true
			break
		}
	}
	return ecos
}

func hasAncestorGradle(dir, root string) bool {
	for parent := filepath.Dir(dir); len(parent) >= len(root); parent = filepath.Dir(parent) {
		if isFile(filepath.Join(parent, "settings.gradle")) || isFile(filepath.Join(parent, "settings.gradle.kts")) ||
			(filepath.Base(dir) == "android" && (isFile(filepath.Join(parent, "pubspec.yaml")) || isFile(filepath.Join(parent, "package.json")))) {
			return true
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	return false
}

func isJSWorkspaceRoot(p *Project) bool {
	if p.Entries["pnpm-workspace.yaml"] || p.Entries["lerna.json"] || p.Entries["nx.json"] || p.Entries["turbo.json"] {
		return true
	}
	if s, err := readSmall(filepath.Join(p.Path, "package.json")); err == nil {
		var pkg struct {
			Workspaces json.RawMessage `json:"workspaces"`
		}
		if json.Unmarshal([]byte(s), &pkg) == nil && len(pkg.Workspaces) > 0 {
			return true
		}
	}
	return false
}

var noDescend = map[string]bool{
	".git": true, ".svn": true, ".hg": true, ".jj": true, ".Trash": true,
	"node_modules": true, "bower_components": true, "jspm_packages": true,
	".next": true, ".nuxt": true, ".output": true, ".svelte-kit": true,
	".turbo": true, ".nx": true, ".moon": true, ".sst": true, ".mastra": true,
	".medusa": true, ".open-next": true, ".serverless": true, ".vitepress": true,
	".astro": true, ".nitro": true, ".strapi": true, "cdk.out": true,
	"test-results": true, "playwright-report": true, "blob-report": true,
	".parcel-cache": true, ".angular": true, ".expo": true, ".docusaurus": true,
	".react-router": true, ".vinxi": true, ".tanstack": true, ".wrangler": true,
	".vercel": true, ".netlify": true, ".yarn": true, ".cache": true,
	".firebase": true, ".pnpm-store": true, ".nyc_output": true, "storybook-static": true,
	"Pods": true, "DerivedData": true, ".gradle": true, "target": true,
	".venv": true, "venv": true, "__pycache__": true, ".tox": true, ".nox": true,
	".pytest_cache": true, ".mypy_cache": true, ".ruff_cache": true,
	".dart_tool": true, "build": true, "dist": true, "vendor": true,
	".zig-cache": true, "zig-out": true, "_build": true, "deps": true,
	"obj": true, "bin": true, "Library": true, ".godot": true, ".build": true,
	".idea": true, ".vscode": true,
}

func walkRoot(ctx context.Context, root string, maxDepth int, visit func(dir string, entries []fs.DirEntry)) {
	type frame struct {
		path  string
		depth int
	}
	stack := []frame{{path: filepath.Clean(root), depth: 0}}
	for len(stack) > 0 {
		if ctx.Err() != nil {
			return
		}
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		entries, err := os.ReadDir(cur.path)
		if err != nil {
			continue
		}
		visit(cur.path, entries)
		if cur.depth >= maxDepth {
			continue
		}
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if noDescend[name] {
				continue
			}
			if strings.HasPrefix(name, ".") && name != ".worktrees" && name != ".claude" && name != ".codex" {
				continue
			}
			stack = append(stack, frame{path: filepath.Join(cur.path, name), depth: cur.depth + 1})
		}
	}
}

func isDir(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.IsDir()
}

func isFile(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular()
}

func readSmall(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() || fi.Size() > 1<<20 {
		return "", fs.ErrInvalid
	}
	b, err := os.ReadFile(path)
	return string(b), err
}
