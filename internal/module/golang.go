package module

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
)

func Go() Module {
	return Module{ID: "go", Name: "Go", Scan: scanGo}
}

func scanGo(ctx context.Context, env *Env) Result {
	var r Result
	goBin, err := env.LookPath("go")
	if err != nil {
		return r
	}
	out, err := env.Output(ctx, nil, goBin, "env", "-json", "GOCACHE", "GOMODCACHE")
	if err != nil {
		r.Warnings = append(r.Warnings, "go env: "+err.Error())
		return r
	}
	var vars struct{ GOCACHE, GOMODCACHE string }
	if err := json.Unmarshal(out, &vars); err != nil {
		r.Warnings = append(r.Warnings, "go env: unreadable output; Go caches skipped")
		return r
	}

	goActive := env.AnyRunning("go", "compile", "link", "vet", "cgo", "gopls", "dlv", "test2json")
	if len(goActive) == 0 && env.Procs != nil {
		if vars.GOCACHE != "" {
			goActive = append(goActive, env.Procs.Inside(vars.GOCACHE)...)
		}
		if vars.GOMODCACHE != "" {
			goActive = append(goActive, env.Procs.Inside(vars.GOMODCACHE)...)
		}
	}
	goLiveDetail := ""
	if len(goActive) > 0 {
		goLiveDetail = "Go toolchain process running (" + procs.FormatList(goActive, 3) + "); cleaning mid-build races with writes and fails with directory-not-empty"
	}

	if vars.GOCACHE != "" && vars.GOCACHE != "off" {
		cacheEnv := *env
		cacheEnv.Measure = func(root string) Measured {
			var total Measured
			entries, err := os.ReadDir(root)
			if err != nil {
				return Measured{Missing: os.IsNotExist(err), Unreadable: true}
			}
			for _, entry := range entries {
				n := entry.Name()
				const hex = "0123456789abcdef"
				if n != "log.txt" && !(len(n) == 2 && strings.IndexByte(hex, n[0]) >= 0 && strings.IndexByte(hex, n[1]) >= 0) {
					continue
				}
				m := env.Measure(filepath.Join(root, n))
				total.Bytes += m.Bytes
				total.Frees += m.Frees
				total.Repo = total.Repo || m.Repo
				total.Unreadable = total.Unreadable || m.Unreadable
			}
			return total
		}
		if it, ok := build(&cacheEnv, spec{
			source: "go", category: item.Go, kind: "go-build-cache", name: "Go build cache", path: vars.GOCACHE,
			argv:    []string{goBin, "clean", "-cache"},
			explain: "Compiled packages and test results that go build and go test reuse (includes -testcache).",
			regen:   "the next go build (slower once)", regrows: true,
		}); ok {
			if goLiveDetail != "" {
				it.Add("go_running", item.Live, goLiveDetail)
			}
			r.Items = append(r.Items, it)
		}
	}
	if vars.GOMODCACHE != "" {
		if it, ok := build(env, spec{
			source: "go", category: item.Go, kind: "go-mod-cache", name: "Go module cache", path: vars.GOMODCACHE,
			argv:    []string{goBin, "clean", "-modcache"},
			explain: "Downloaded module sources. Every project re-downloads what it needs.",
			regen:   "go mod download, or the next build (network)", regrows: true,
		}); ok {
			if strings.HasPrefix(vars.GOMODCACHE, env.Home) && strings.Contains(filepath.ToSlash(vars.GOMODCACHE), "/pkg/mod") {
				it.Note = joinNote(it.Note, "installed tools in ~/go/bin are kept")
			}
			if goLiveDetail != "" {
				it.Add("go_running", item.Live, goLiveDetail)
			}
			r.Items = append(r.Items, it)
		}
	}
	if lint, err := env.LookPath("golangci-lint"); err == nil {
		if out, err := env.Output(ctx, nil, lint, "cache", "status"); err == nil {
			lintActive := env.AnyRunning("golangci-lint")
			for _, l := range strings.Split(string(out), "\n") {
				if dir, ok := strings.CutPrefix(strings.TrimSpace(l), "Dir: "); ok {
					if it, ok := build(env, spec{
						source: "go", category: item.Go, kind: "golangci-lint-cache", name: "golangci-lint cache", path: dir,
						argv:    []string{lint, "cache", "clean"},
						explain: "Analysis results golangci-lint reuses between runs.",
						regen:   "the next golangci-lint run", regrows: true,
					}); ok {
						if len(lintActive) > 0 {
							it.Add("golangci_lint_running", item.Live, "golangci-lint is running ("+procs.FormatList(lintActive, 2)+")")
						}
						r.Items = append(r.Items, it)
					}
				}
			}
		}
	}
	if goplsCache := userCacheDir(env, "gopls"); isDir(goplsCache) {
		if it, ok := build(env, spec{
			source: "go", category: item.Go, kind: "gopls-cache", name: "gopls analysis cache", path: goplsCache,
			explain: "Persistent file-backed analysis cache for the Go language server (gopls).",
			regen:   "gopls rebuilds it automatically on next editor session", regrows: true,
		}); ok {
			if ps := env.AnyRunning("gopls"); len(ps) > 0 {
				it.Add("gopls_running", item.Live, "gopls is running ("+procs.FormatList(ps, 2)+") and holds this cache")
			}
			r.Items = append(r.Items, it)
		}
	}
	for _, extra := range []struct {
		dir, kind, name, procName, explain, regen string
	}{
		{userCacheDir(env, "staticcheck"), "staticcheck-cache", "staticcheck cache", "staticcheck", "Cached static analysis facts for Go staticcheck.", "the next staticcheck run"},
		{userCacheDir(env, "goimports"), "goimports-cache", "goimports cache", "goimports", "Cached package index used by goimports.", "the next goimports run"},
		{userCacheDir(env, "govulncheck"), "govulncheck-cache", "govulncheck cache", "govulncheck", "Cached Go vulnerability database queries.", "the next govulncheck run"},
	} {
		if !isDir(extra.dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "go", category: item.Go, kind: extra.kind, name: extra.name, path: extra.dir,
			explain: extra.explain, regen: extra.regen, regrows: true,
		}); ok {
			if ps := env.AnyRunning(extra.procName); len(ps) > 0 {
				it.Add(extra.procName+"_running", item.Live, extra.procName+" is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
	}
	return r
}

func userCacheDir(env *Env, parts ...string) string {
	var base string
	switch env.OS {
	case "darwin":
		base = filepath.Join(env.Home, "Library", "Caches")
	case "windows":
		base = env.Getenv("LOCALAPPDATA")
		if base == "" {
			base = filepath.Join(env.Home, "AppData", "Local")
		}
	default:
		base = env.Getenv("XDG_CACHE_HOME")
		if base == "" {
			base = filepath.Join(env.Home, ".cache")
		}
	}
	return filepath.Join(append([]string{base}, parts...)...)
}
