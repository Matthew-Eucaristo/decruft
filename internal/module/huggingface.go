package module

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
)

// HuggingFace: the Hub cache, read and removed only through `hf cache`. Its
// shared blob store is internal to huggingface_hub, so decruft never deletes
// files there itself.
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
	var r Result
	hf, err := env.LookPath("hf")
	hub := hubCache(env)
	if err != nil || !isDir(hub) {
		return r
	}
	out, err := env.Output(ctx, nil, hf, "cache", "prune", "--dry-run", "--format", "json")
	if err != nil {
		r.Warnings = append(r.Warnings, "hf cache prune --dry-run: "+err.Error())
		return r
	}
	var p hfPrune
	if len(bytes.TrimSpace(out)) == 0 {
		p.Size = "0"
	} else if err := json.Unmarshal(out, &p); err != nil {
		r.Warnings = append(r.Warnings, "hf cache prune --dry-run: unrecognised output; Hugging Face skipped")
		return r
	}
	if n := parseSize(p.Size); n > 0 {
		it, _ := build(env, spec{
			source: "huggingface", category: item.Packages, kind: "hf-prune", name: "Hugging Face: files no cached model uses",
			argv:    []string{hf, "cache", "prune", "--yes"},
			explain: "Revisions no branch or tag points to, interrupted downloads, and shared blobs no cached repo references. Models in use stay.",
			regen:   "nothing uses them",
		})
		it.Bytes, it.Frees = n, n
		it.Note = "per hf cache prune --dry-run"
		r.Items = append(r.Items, it)
	}
	out, err = env.Output(ctx, nil, hf, "cache", "ls", "--format", "json")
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
			source: "huggingface", category: item.Packages, kind: "hf-repo", name: "Hugging Face " + repo.RepoType + " · " + repo.RepoID,
			argv: []string{hf, "cache", "rm", repo.ID, "--yes"}, level: item.Review, upTo: true,
			explain: "A downloaded model, dataset or space. Files it shares with another cached repo stay.",
			regen:   "downloaded again on next use (network)",
		}, repo.ID)
		it.Bytes, it.Frees = n, n
		it.Path = filepath.Join(hub, strings.ReplaceAll(repo.RepoType+"s--"+repo.RepoID, "/", "--"))
		if repo.LastAccessed != "" {
			it.Note = "last used " + repo.LastAccessed
		}
		r.Items = append(r.Items, it)
	}
	return r
}

// hubCache resolves the Hub cache folder the way huggingface_hub documents it:
// HF_HUB_CACHE, else HF_HOME/hub, else XDG_CACHE_HOME/huggingface/hub, else
// ~/.cache/huggingface/hub.
func hubCache(env *Env) string {
	if d := env.Getenv("HF_HUB_CACHE"); d != "" {
		return d
	}
	if d := env.Getenv("HF_HOME"); d != "" {
		return filepath.Join(d, "hub")
	}
	if d := env.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, "huggingface", "hub")
	}
	return filepath.Join(env.Home, ".cache", "huggingface", "hub")
}
