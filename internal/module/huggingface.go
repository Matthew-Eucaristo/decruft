package module

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
)

// HuggingFace: the Hub cache, read and removed only through `hf cache` (2.0
// and later, the first with `prune --format json`). Its shared blob store is
// internal to huggingface_hub, so decruft never deletes files there itself.
func HuggingFace() Module {
	return Module{ID: "huggingface", Name: "Hugging Face", Scan: scanHuggingFace}
}

type hfPrune struct {
	Revisions   int    `json:"revisions"`
	Incomplete  int    `json:"incomplete"`
	SharedBlobs int    `json:"shared_blobs"`
	Size        string `json:"size"`
}

type hfRepo struct {
	ID           string `json:"id"`
	RepoID       string `json:"repo_id"`
	RepoType     string `json:"repo_type"`
	Size         string `json:"size"`
	LastAccessed string `json:"last_accessed"`
}

func scanHuggingFace(ctx context.Context, env *Env) Result {
	return scanHuggingFaceInto(ctx, env, "huggingface", item.Packages)
}

func scanHuggingFaceInto(ctx context.Context, env *Env, source string, cat item.Category) Result {
	var r Result
	hf, err := env.LookPath("hf")
	hub := hubCache(env)
	if err != nil || !isDir(hub) || !hfModern(ctx, env, hf) {
		return r
	}
	dir := "--cache-dir=" + hub
	if out, err := env.Output(ctx, nil, hf, "cache", "prune", dir, "--dry-run", "--format", "json"); err != nil {
		r.Warnings = append(r.Warnings, "hf cache prune --dry-run: "+err.Error())
	} else if it, ok, err := hfPruneItem(env, source, cat, hf, dir, out); err != nil {
		r.Warnings = append(r.Warnings, "hf cache prune --dry-run: "+err.Error())
	} else if ok {
		protectPath(env, &it, hub, Measured{})
		it.Evidence = append(it.Evidence, verifiedIdentity(&it, hub))
		r.Items = append(r.Items, it)
	}
	out, err := env.Output(ctx, nil, hf, "cache", "ls", dir, "--format", "json")
	if err != nil {
		r.Warnings = append(r.Warnings, "hf cache ls: "+err.Error())
		return r
	}
	var repos []hfRepo
	if err := json.Unmarshal(out, &repos); err != nil {
		r.Warnings = append(r.Warnings, "hf cache ls: unrecognised output; Hugging Face models skipped")
		return r
	}
	for _, repo := range repos {
		n := parseSize(repo.Size)
		if n <= 0 || repo.ID == "" {
			continue
		}
		it, _ := build(env, spec{
			source: source, category: cat, kind: "hf-repo", name: "Hugging Face " + repo.RepoType + " · " + repo.RepoID,
			argv: []string{hf, "cache", "rm", dir, repo.ID, "--yes"}, level: item.Review, upTo: true,
			explain: "A downloaded model, dataset or space. Files it shares with another cached repo stay.",
			regen:   "downloaded again on next use (network)",
		}, repo.ID)
		it.Bytes, it.Frees = n, n
		it.Path = filepath.Join(hub, strings.ReplaceAll(repo.RepoType+"s--"+repo.RepoID, "/", "--"))
		protectPath(env, &it, it.Path, Measured{})
		it.Evidence = append(it.Evidence, verifiedIdentity(&it, it.Path))
		if repo.LastAccessed != "" {
			it.Note = "last used " + repo.LastAccessed
		}
		r.Items = append(r.Items, it)
	}
	return r
}

// hfPruneItem turns prune's dry run into an item. Only unreferenced shared
// blobs are safe: a revision without a ref may be one pinned by commit hash,
// and an .incomplete file may be a download in progress.
func hfPruneItem(env *Env, source string, cat item.Category, hf, dir string, out []byte) (item.Item, bool, error) {
	var p hfPrune
	if len(bytes.TrimSpace(out)) > 0 {
		if err := json.Unmarshal(out, &p); err != nil {
			return item.Item{}, false, fmt.Errorf("unrecognised output; Hugging Face prune skipped")
		}
	}
	n := parseSize(p.Size)
	if n <= 0 {
		return item.Item{}, false, nil
	}
	it, _ := build(env, spec{
		source: source, category: cat, kind: "hf-prune", name: "Hugging Face: files no cached model uses",
		argv:    []string{hf, "cache", "prune", dir, "--yes"},
		explain: "Shared blobs no cached repo references, revisions no branch or tag points to, and interrupted downloads.",
		regen:   "downloaded again if something asks for them (network)",
	})
	it.Bytes, it.Frees = n, n
	it.Note = "per hf cache prune --dry-run"
	if p.Revisions > 0 {
		it.Add("hf_detached", item.Review, fmt.Sprintf("%d revision(s) with no branch or tag; one downloaded by commit hash (a pinned model) has none either", p.Revisions))
	}
	if p.Incomplete > 0 {
		it.Add("hf_incomplete", item.Review, fmt.Sprintf("%d incomplete download(s); one may still be downloading", p.Incomplete))
	}
	return it, true, nil
}

// hfModern reports an hf of 2.0 or later; older ones have no prune --format.
func hfModern(ctx context.Context, env *Env, hf string) bool {
	out, err := env.Output(ctx, nil, hf, "version")
	if err != nil {
		return false
	}
	v := strings.TrimSpace(strings.TrimPrefix(firstLine(out), "version="))
	major, err := strconv.Atoi(strings.SplitN(v, ".", 2)[0])
	return err == nil && major >= 2
}

// hubCache resolves the Hub cache folder as huggingface_hub does:
// HF_HUB_CACHE, else the legacy HUGGINGFACE_HUB_CACHE, else HF_HOME/hub,
// with HF_HOME defaulting to XDG_CACHE_HOME/huggingface or
// ~/.cache/huggingface; ~ and $VARS are expanded.
func hubCache(env *Env) string {
	expand := func(p string) string {
		p = os.Expand(p, env.Getenv)
		if p == "~" || strings.HasPrefix(p, "~/") {
			p = filepath.Join(env.Home, p[1:])
		}
		return filepath.Clean(p)
	}
	for _, k := range []string{"HF_HUB_CACHE", "HUGGINGFACE_HUB_CACHE"} {
		if d := env.Getenv(k); d != "" {
			return expand(d)
		}
	}
	if d := env.Getenv("HF_HOME"); d != "" {
		return filepath.Join(expand(d), "hub")
	}
	if d := env.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(expand(d), "huggingface", "hub")
	}
	return filepath.Join(env.Home, ".cache", "huggingface", "hub")
}
