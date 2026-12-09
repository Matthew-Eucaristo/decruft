package workspace

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	reGradleDist  = regexp.MustCompile(`distributionUrl\s*=.*gradle-([0-9]+(?:\.[0-9]+)+)`)
	reNDKLiteral  = regexp.MustCompile(`\bndkVersion\s*(?:=\s*)?["']([0-9]+(?:\.[0-9]+)+)["']`)
	reNDKFlutter  = regexp.MustCompile(`\bndkVersion\s*(?:=\s*)?flutter\.ndkVersion\b`)
	rePropNDK     = regexp.MustCompile(`^\s*[A-Za-z0-9_.]*ndkVersion\s*[=:]\s*([0-9]+(?:\.[0-9]+)+)\s*$`)
	reTomlNDK     = regexp.MustCompile(`^\s*ndkVersion\s*=\s*"([0-9]+(?:\.[0-9]+)+)"`)
	reGoModVer    = regexp.MustCompile(`(?m)^(?:go|toolchain)\s+(go)?([0-9]+(?:\.[0-9]+)+)`)
	reRustChannel = regexp.MustCompile(`(?m)^\s*channel\s*=\s*"([^"]+)"`)
	reMiseTool    = regexp.MustCompile(`(?m)^\s*(node|python|rust|go|ruby|flutter|java)\s*=\s*"([^"]+)"`)
)

func enrichProject(p *Project, idx *Index, flutterDefaultNDK string) {
	if p.HasEco(EcoNode) {
		parsePackageJSON(p, idx)
	}
	if p.HasEco(EcoGradle) || p.Dirs["android"] {
		parseGradleAndNDK(p, idx, flutterDefaultNDK)
	}
	if p.HasEco(EcoRust) {
		parseRustToolchain(p, idx)
	}
	if p.HasEco(EcoGo) {
		parseGoMod(p, idx)
	}
	if p.HasEco(EcoFlutter) || p.HasEco(EcoDart) {
		parseFlutterVersion(p, idx)
	}
	if p.HasEco(EcoPython) {
		parsePythonMeta(p, idx)
	}
	if p.HasEco(EcoRuby) {
		parseRubyVersion(p, idx)
	}
	parseUniversalVersionFiles(p, idx)
	detectLockfile(p)
}

func parsePackageJSON(p *Project, idx *Index) {
	s, err := readSmall(filepath.Join(p.Path, "package.json"))
	if err != nil {
		return
	}
	var pkg struct {
		Name            string            `json:"name"`
		PackageManager  string            `json:"packageManager"`
		Engines         map[string]string `json:"engines"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
		PeerDeps        map[string]string `json:"peerDependencies"`
		OptionalDeps    map[string]string `json:"optionalDependencies"`
	}
	if json.Unmarshal([]byte(s), &pkg) != nil {
		return
	}
	if pkg.Name != "" {
		p.PackageName = pkg.Name
	}
	p.PackageManager = pkg.PackageManager
	deps := make(map[string]bool, len(pkg.Dependencies)+len(pkg.DevDependencies))
	for _, m := range []map[string]string{pkg.Dependencies, pkg.DevDependencies, pkg.PeerDeps, pkg.OptionalDeps} {
		for k := range m {
			deps[k] = true
		}
	}
	p.NodeDeps = deps
	if v := pkg.Engines["node"]; v != "" {
		for _, tok := range extractVersionNums(v) {
			idx.addVersion(idx.NodeVersions, tok, p.Name)
		}
	}
	if deps["playwright"] || deps["@playwright/test"] || deps["playwright-core"] {
		if !slices.Contains(idx.UsesPlaywright, p.Name) {
			idx.UsesPlaywright = append(idx.UsesPlaywright, p.Name)
		}
	}
	if deps["puppeteer"] || deps["puppeteer-core"] {
		if !slices.Contains(idx.UsesPuppeteer, p.Name) {
			idx.UsesPuppeteer = append(idx.UsesPuppeteer, p.Name)
		}
	}
	if deps["cypress"] {
		if !slices.Contains(idx.UsesCypress, p.Name) {
			idx.UsesCypress = append(idx.UsesCypress, p.Name)
		}
	}
	for _, vf := range []string{".nvmrc", ".node-version"} {
		if b, err := readSmall(filepath.Join(p.Path, vf)); err == nil {
			v := strings.TrimPrefix(strings.TrimSpace(firstNonComment(b)), "v")
			if v != "" {
				idx.addVersion(idx.NodeVersions, v, p.Name)
			}
		}
	}
}

func parseGradleAndNDK(p *Project, idx *Index, flutterDefaultNDK string) {
	if filepath.Base(p.Path) == "android" {
		return
	}
	android := p.Path
	if p.Dirs["android"] {
		android = filepath.Join(p.Path, "android")
	}
	for _, wp := range []string{
		filepath.Join(p.Path, "gradle", "wrapper", "gradle-wrapper.properties"),
		filepath.Join(android, "gradle", "wrapper", "gradle-wrapper.properties"),
	} {
		if s, err := readSmall(wp); err == nil {
			if m := reGradleDist.FindStringSubmatch(s); m != nil {
				idx.addVersion(idx.GradleVersions, m[1], p.Name)
			}
		}
	}
	foundNDK := false
	for _, f := range []string{
		filepath.Join(android, "app", "build.gradle"), filepath.Join(android, "app", "build.gradle.kts"),
		filepath.Join(android, "build.gradle"), filepath.Join(android, "build.gradle.kts"),
	} {
		s, err := readSmall(f)
		if err != nil {
			continue
		}
		for _, m := range reNDKLiteral.FindAllStringSubmatch(s, -1) {
			idx.addVersion(idx.NDKVersions, m[1], p.Name)
			foundNDK = true
		}
		if flutterDefaultNDK != "" && reNDKFlutter.MatchString(s) {
			idx.addVersion(idx.NDKVersions, flutterDefaultNDK, p.Name)
			foundNDK = true
		}
	}
	if v := firstLineMatch(filepath.Join(android, "gradle.properties"), rePropNDK); v != "" {
		idx.addVersion(idx.NDKVersions, v, p.Name)
		foundNDK = true
	}
	if !foundNDK {
		if v := firstLineMatch(filepath.Join(p.Path, "node_modules", "react-native", "gradle", "libs.versions.toml"), reTomlNDK); v != "" {
			idx.addVersion(idx.NDKVersions, v, p.Name)
		}
	}
}

func parseRustToolchain(p *Project, idx *Index) {
	if s, err := readSmall(filepath.Join(p.Path, "rust-toolchain.toml")); err == nil {
		if m := reRustChannel.FindStringSubmatch(s); m != nil {
			idx.addVersion(idx.RustToolchains, m[1], p.Name)
		}
	}
	if s, err := readSmall(filepath.Join(p.Path, "rust-toolchain")); err == nil {
		if v := strings.TrimSpace(firstNonComment(s)); v != "" {
			idx.addVersion(idx.RustToolchains, v, p.Name)
		}
	}
}

func parseGoMod(p *Project, idx *Index) {
	if s, err := readSmall(filepath.Join(p.Path, "go.mod")); err == nil {
		for _, m := range reGoModVer.FindAllStringSubmatch(s, -1) {
			idx.addVersion(idx.GoVersions, m[2], p.Name)
		}
	}
}

func parseFlutterVersion(p *Project, idx *Index) {
	if s, err := readSmall(filepath.Join(p.Path, ".fvmrc")); err == nil {
		var f struct {
			Flutter string `json:"flutter"`
		}
		if json.Unmarshal([]byte(s), &f) == nil && f.Flutter != "" {
			idx.addVersion(idx.FlutterVersions, f.Flutter, p.Name)
		}
	}
	if s, err := readSmall(filepath.Join(p.Path, ".fvm", "fvm_config.json")); err == nil {
		var f struct {
			FlutterSDKVersion string `json:"flutterSdkVersion"`
		}
		if json.Unmarshal([]byte(s), &f) == nil && f.FlutterSDKVersion != "" {
			idx.addVersion(idx.FlutterVersions, f.FlutterSDKVersion, p.Name)
		}
	}
}

func parsePythonMeta(p *Project, idx *Index) {
	if s, err := readSmall(filepath.Join(p.Path, ".python-version")); err == nil {
		if v := strings.TrimSpace(firstNonComment(s)); v != "" {
			idx.addVersion(idx.PythonVersions, v, p.Name)
		}
	}
}

func parseRubyVersion(p *Project, idx *Index) {
	if s, err := readSmall(filepath.Join(p.Path, ".ruby-version")); err == nil {
		if v := strings.TrimSpace(firstNonComment(s)); v != "" {
			idx.addVersion(idx.RubyVersions, v, p.Name)
		}
	}
}

func parseUniversalVersionFiles(p *Project, idx *Index) {
	if s, err := readSmall(filepath.Join(p.Path, ".tool-versions")); err == nil {
		for _, line := range strings.Split(s, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			addToolVersion(idx, f[0], f[1], p.Name)
		}
	}
	for _, mf := range []string{"mise.toml", ".mise.toml"} {
		if s, err := readSmall(filepath.Join(p.Path, mf)); err == nil {
			for _, m := range reMiseTool.FindAllStringSubmatch(s, -1) {
				addToolVersion(idx, m[1], m[2], p.Name)
			}
		}
	}
}

func addToolVersion(idx *Index, tool, ver, proj string) {
	switch tool {
	case "nodejs", "node":
		idx.addVersion(idx.NodeVersions, ver, proj)
	case "python":
		idx.addVersion(idx.PythonVersions, ver, proj)
	case "rust":
		idx.addVersion(idx.RustToolchains, ver, proj)
	case "golang", "go":
		idx.addVersion(idx.GoVersions, ver, proj)
	case "ruby":
		idx.addVersion(idx.RubyVersions, ver, proj)
	case "flutter":
		idx.addVersion(idx.FlutterVersions, ver, proj)
	}
}

func detectLockfile(p *Project) {
	locks := []string{
		"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "bun.lock", "bun.lockb", "deno.lock",
		"Cargo.lock", "uv.lock", "poetry.lock", "pdm.lock", "Pipfile.lock", "requirements.txt",
		"pubspec.lock", "composer.lock", "Gemfile.lock", "Podfile.lock", "mix.lock", "Package.resolved",
	}
	for _, name := range locks {
		if p.Entries[name] {
			p.HasLockfile = true
			if fi, err := os.Stat(filepath.Join(p.Path, name)); err == nil && fi.ModTime().After(p.LockfileTime) {
				p.LockfileTime = fi.ModTime()
			}
		}
	}
	if !p.HasLockfile && p.WorkspaceRoot != nil && p.WorkspaceRoot.HasLockfile {
		p.HasLockfile = true
		p.LockfileTime = p.WorkspaceRoot.LockfileTime
	}
}

func firstNonComment(s string) string {
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			return line
		}
	}
	return ""
}

func firstLineMatch(path string, re *regexp.Regexp) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := re.FindStringSubmatch(sc.Text()); m != nil {
			return m[1]
		}
	}
	return ""
}

var reVerNum = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)*`)

func extractVersionNums(s string) []string {
	return reVerNum.FindAllString(s, -1)
}
