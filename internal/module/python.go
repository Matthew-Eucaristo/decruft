package module

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Python() Module {
	return Module{ID: "python", Name: "Python & ML", Scan: scanPython}
}

const uvLockTimeout = "UV_LOCK_TIMEOUT=10"

func scanPython(ctx context.Context, env *Env) Result {
	var r Result
	now := env.Clock()

	// 1. Package manager caches (official CLI commands)
	if uv, err := env.LookPath("uv"); err == nil {
		if out, err := env.Output(ctx, nil, uv, "cache", "dir"); err != nil {
			r.Warnings = append(r.Warnings, "uv cache dir: "+err.Error())
		} else if dir := firstLine(out); dir != "" {
			if it, ok := build(env, spec{
				source: "python", category: item.Python, kind: "uv-cache", name: "uv cache", path: dir,
				argv: []string{uv, "cache", "prune"}, env: []string{uvLockTimeout}, upTo: true,
				explain: "Wheels, sources and environments uv reuses. prune removes only unused entries.",
				regen:   "uv sync / uv pip install (network)", regrows: true,
			}); ok {
				if ps := env.AnyRunning("uv", "uvx"); len(ps) > 0 {
					it.Add("uv_running", item.Live, "uv process running ("+procs.FormatList(ps, 2)+") holds the cache lock")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	for _, name := range []string{"pip3", "pip"} {
		pip, err := env.LookPath(name)
		if err != nil {
			continue
		}
		out, err := env.Output(ctx, nil, pip, "cache", "dir")
		if err != nil {
			if !strings.Contains(err.Error(), "disabled") {
				r.Warnings = append(r.Warnings, name+" cache dir: "+err.Error())
			}
			break
		}
		if dir := firstLine(out); dir != "" {
			pipEnv := *env
			pipEnv.Measure = func(root string) Measured {
				var total Measured
				for _, name := range []string{"http", "http-v2", "wheels"} {
					path := filepath.Join(root, name)
					if !isDir(path) {
						continue
					}
					m := env.Measure(path)
					total.Bytes += m.Bytes
					total.Frees += m.Frees
					total.Repo = total.Repo || m.Repo
					total.Unreadable = total.Unreadable || m.Unreadable
				}
				return total
			}
			if it, ok := build(&pipEnv, spec{
				source: "python", category: item.Python, kind: "pip-cache", upTo: true, name: "pip cache", path: dir,
				argv:    []string{pip, "cache", "purge"},
				explain: "Wheels and HTTP responses pip keeps to avoid downloading again.",
				regen:   "pip install (network)", regrows: true,
			}); ok {
				if ps := env.AnyRunning("pip", "pip3"); len(ps) > 0 {
					it.Add("pip_running", item.Live, "pip is running ("+procs.FormatList(ps, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
		break
	}

	if poetry, err := env.LookPath("poetry"); err == nil {
		if out, err := env.Output(ctx, nil, poetry, "config", "cache-dir"); err == nil {
			if dir := firstLine(out); dir != "" && isDir(dir) {
				if it, ok := build(env, spec{
					source: "python", category: item.Python, kind: "poetry-cache", name: "Poetry cache", path: dir,
					argv:    []string{poetry, "cache", "clear", "--all", "--no-interaction", "."},
					explain: "Cached wheels and repository metadata kept by Poetry.",
					regen:   "poetry install (network)", regrows: true,
				}); ok {
					if ps := env.AnyRunning("poetry"); len(ps) > 0 {
						it.Add("poetry_running", item.Live, "poetry is running ("+procs.FormatList(ps, 2)+")")
					}
					r.Items = append(r.Items, it)
				}
			}
		}
	}

	for _, condaName := range []string{"conda", "mamba", "micromamba"} {
		condaBin, err := env.LookPath(condaName)
		if err != nil {
			continue
		}
		pkgsDir := condaPkgsDir(env)
		if pkgsDir == "" {
			break
		}
		if it, ok := build(env, spec{
			source: "python", category: item.Python, kind: "conda-cache", name: condaName + " package cache", path: pkgsDir,
			argv: []string{condaBin, "clean", "--all", "--yes"}, upTo: true,
			explain: "Cached tarballs, index caches and unused packages in Conda/Mamba.",
			regen:   condaName + " install (network)", regrows: true,
		}); ok {
			if ps := env.AnyRunning("conda", "mamba", "micromamba"); len(ps) > 0 {
				it.Add("conda_running", item.Live, condaName+" is running ("+procs.FormatList(ps, 2)+")")
			}
			r.Items = append(r.Items, it)
		}
		break
	}

	if pdm, err := env.LookPath("pdm"); err == nil {
		if out, err := env.Output(ctx, nil, pdm, "config", "cache_dir"); err == nil {
			if dir := firstLine(out); dir != "" && isDir(dir) {
				if it, ok := build(env, spec{
					source: "python", category: item.Python, kind: "pdm-cache", name: "PDM cache", path: dir,
					argv:    []string{pdm, "cache", "clear"},
					explain: "Cached wheels and metadata kept by PDM.",
					regen:   "pdm install (network)", regrows: true,
				}); ok {
					r.Items = append(r.Items, it)
				}
			}
		}
	}

	// 2. Python project artifacts (virtualenvs and ephemeral caches)
	if env.Workspace != nil {
		for _, p := range env.Workspace.Projects {
			if !p.HasEco(workspace.EcoPython) || env.Workspace.InsideWorktree(p.Path) {
				continue
			}
			projProcs := env.ProcsInside(p.Path)
			for _, venvName := range []string{".venv", "venv", ".virtualenv"} {
				dir := filepath.Join(p.Path, venvName)
				if !isPythonVenv(dir) {
					continue
				}
				it, ok := build(env, spec{
					source: "python", category: item.Python, kind: "python-venv",
					name: p.Name + " · " + venvName, path: dir,
					explain: "Project Python virtual environment.",
					regen:   pythonRecreateCmd(p),
				})
				if !ok {
					continue
				}
				if !p.HasLockfile {
					it.Add("no_lockfile", item.Review, "no lockfile or requirements.txt found; recreating may resolve different packages")
				}
				if p.ActiveWithin(7*24*time.Hour, now) {
					it.Add("recent_project", item.Review, "project changed in the last 7 days")
				}
				if len(projProcs) > 0 {
					it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(projProcs, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
			for _, cacheArt := range []struct{ rel, kind, explain string }{
				{".pytest_cache", "pytest-cache", "pytest last-failed and step cache."},
				{".mypy_cache", "mypy-cache", "mypy incremental type-checking cache."},
				{".ruff_cache", "ruff-cache", "Ruff linter/formatter cache."},
				{".tox", "tox-env", "tox isolated test environments."},
				{".nox", "nox-env", "nox isolated test environments."},
				{"__pycache__", "pycache", "Python bytecode cache."},
				{"htmlcov", "python-htmlcov", "Generated Python HTML coverage report."},
			} {
				dir := filepath.Join(p.Path, cacheArt.rel)
				if !isDir(dir) {
					continue
				}
				it, ok := build(env, spec{
					source: "python", category: item.Python, kind: cacheArt.kind,
					name: p.Name + " · " + cacheArt.rel, path: dir,
					explain: cacheArt.explain, regen: "rebuilt automatically on next run",
				})
				if !ok {
					continue
				}
				if len(projProcs) > 0 {
					it.Add("project_live", item.Live, "process active in project ("+procs.FormatList(projProcs, 2)+")")
				}
				r.Items = append(r.Items, it)
			}
		}
	}

	// 3. Hugging Face cache (integrated into Python & ML, with offline fallback when hf CLI is absent)
	if env.CheckKind == "" || env.CheckKind == "hf-prune" || env.CheckKind == "hf-repo" {
		hfRes := scanHuggingFaceInto(ctx, env, "python", item.Python)
		r.Items = append(r.Items, hfRes.Items...)
		r.Warnings = append(r.Warnings, hfRes.Warnings...)
		if len(hfRes.Items) == 0 {
			if hub := hubCache(env); isDir(hub) {
				for _, d := range subdirs(hub) {
					base := filepath.Base(d)
					if !strings.HasPrefix(base, "models--") && !strings.HasPrefix(base, "datasets--") && !strings.HasPrefix(base, "spaces--") {
						continue
					}
					label := strings.ReplaceAll(strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(base, "models--"), "datasets--"), "spaces--"), "--", "/")
					if it, ok := build(env, spec{
						source: "python", category: item.Python, kind: "hf-repo",
						name: "Hugging Face · " + label, path: d, level: item.Review,
						explain: "Cached Hugging Face model or dataset folder.",
						regen:   "re-downloaded on next use (network)",
					}); ok {
						r.Items = append(r.Items, it)
					}
				}
			}
		}
	}

	// 4. Ollama local models & LM Studio / llama.cpp / Jan / GPT4All
	if env.CheckKind == "" || env.CheckKind == "ollama-model" {
		r.Items = append(r.Items, scanOllama(ctx, env)...)
	}
	for _, lmBase := range []string{
		filepath.Join(env.Home, ".lmstudio", "models"),
		filepath.Join(env.Home, ".cache", "lm-studio", "models"),
	} {
		if !isDir(lmBase) {
			continue
		}
		lmRunning := env.AnyRunning("LM Studio", "lms")
		for _, pub := range subdirs(lmBase) {
			for _, modelDir := range subdirs(pub) {
				if it, ok := build(env, spec{
					source: "python", category: item.Python, kind: "lmstudio-model",
					name: "LM Studio model · " + filepath.Base(pub) + "/" + filepath.Base(modelDir), path: modelDir,
					level:   item.Review,
					explain: "Local GGUF/MLX model weights downloaded by LM Studio.",
					regen:   "re-download in LM Studio (network)",
				}); ok {
					if len(lmRunning) > 0 {
						it.Add("lmstudio_running", item.Live, "LM Studio is running ("+procs.FormatList(lmRunning, 2)+")")
					}
					r.Items = append(r.Items, it)
				}
			}
		}
		break
	}

	// 5. PyTorch, Whisper, Keras, MLX, llama.cpp, puccinialin, pre-commit, ruff, pipx caches
	torchDir := env.Getenv("TORCH_HOME")
	if torchDir == "" {
		torchDir = filepath.Join(env.Home, ".cache", "torch")
	}
	for _, ml := range []struct {
		dir, kind, name, explain string
		level                    item.Level
	}{
		{torchDir, "torch-cache", "PyTorch hub & model cache", "Pretrained PyTorch weights and Torch Hub downloads.", item.Review},
		{filepath.Join(env.Home, ".cache", "whisper"), "whisper-cache", "OpenAI Whisper models", "Downloaded Whisper speech-to-text checkpoints.", item.Review},
		{filepath.Join(env.Home, ".keras", "models"), "keras-models", "Keras cached models", "Downloaded Keras pretrained model weights.", item.Review},
		{filepath.Join(env.Home, ".cache", "mlx"), "mlx-cache", "MLX cache", "Cached Apple MLX compilation artifacts and downloads.", item.Review},
		{userCacheDir(env, "llama.cpp"), "llamacpp-cache", "llama.cpp model cache", "Downloaded GGUF models cached by llama.cpp.", item.Review},
		{filepath.Join(env.Home, ".cache", "gpt4all"), "gpt4all-models", "GPT4All models", "Downloaded local LLM weights for GPT4All.", item.Review},
		{filepath.Join(env.Home, ".cache", "fastembed"), "fastembed-cache", "FastEmbed ONNX models", "Cached local embedding models for FastEmbed.", item.Review},
		{filepath.Join(env.Home, ".cache", "matplotlib"), "matplotlib-cache", "Matplotlib font cache", "Cached font metrics built by Matplotlib.", item.Safe},
		{userCacheDir(env, "puccinialin"), "puccinialin-cache", "Puccinialin / Maturin wheel cache", "Cached Rust/Python cross-build toolchain artifacts.", item.Safe},
		{filepath.Join(env.Home, ".cache", "pre-commit"), "pre-commit-cache", "pre-commit hook environments", "Cached virtual environments created by pre-commit.", item.Safe},
		{userCacheDir(env, "ruff"), "ruff-global-cache", "Ruff global cache", "Global lint/format cache kept by Ruff.", item.Safe},
		{filepath.Join(env.Home, ".local", "pipx", ".cache"), "pipx-cache", "pipx download cache", "Cached packages downloaded by pipx.", item.Safe},
	} {
		if !isDir(ml.dir) {
			continue
		}
		if it, ok := build(env, spec{
			source: "python", category: item.Python, kind: ml.kind, name: ml.name, path: ml.dir,
			level: ml.level, explain: ml.explain, regen: "re-downloaded automatically on next use",
		}); ok {
			if ps := env.ProcsInside(ml.dir); len(ps) > 0 {
				it.Add("ml_live", item.Live, "in use by "+procs.FormatList(ps, 2))
			}
			r.Items = append(r.Items, it)
		}
	}
	return r
}

func scanOllama(ctx context.Context, env *Env) []item.Item {
	ollama, err := env.LookPath("ollama")
	if err != nil {
		return nil
	}
	out, err := env.Output(ctx, nil, ollama, "list")
	if err != nil {
		return nil
	}
	loaded := map[string]bool{}
	if psOut, err := env.Output(ctx, nil, ollama, "ps"); err == nil {
		for i, line := range strings.Split(string(psOut), "\n") {
			if i == 0 || strings.TrimSpace(line) == "" {
				continue
			}
			if f := strings.Fields(line); len(f) > 0 {
				loaded[f[0]] = true
			}
		}
	}
	var items []item.Item
	for i, line := range strings.Split(string(out), "\n") {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		name := f[0]
		sz := parseSize(f[2] + f[3])
		if sz <= 0 {
			continue
		}
		it, _ := build(env, spec{
			source: "python", category: item.Python, kind: "ollama-model",
			name:    "Ollama model · " + name,
			argv:    []string{ollama, "rm", name},
			level:   item.Review,
			explain: "Local LLM model stored by Ollama.",
			regen:   "ollama pull " + name + " (network)",
		}, name)
		it.Bytes, it.Frees = sz, sz
		if len(f) > 4 {
			it.Note = "modified " + strings.Join(f[4:], " ")
		}
		if loaded[name] {
			it.Add("ollama_loaded", item.Live, "model is currently loaded in Ollama")
		}
		items = append(items, it)
	}
	return items
}

func isPythonVenv(dir string) bool {
	if !isDir(dir) {
		return false
	}
	return isFile(filepath.Join(dir, "pyvenv.cfg"))
}

func pythonRecreateCmd(p *workspace.Project) string {
	switch {
	case p.Entries["uv.lock"]:
		return "uv sync"
	case p.Entries["poetry.lock"]:
		return "poetry install"
	case p.Entries["pdm.lock"]:
		return "pdm install"
	case p.Entries["Pipfile.lock"]:
		return "pipenv install"
	case p.Entries["requirements.txt"]:
		return "python -m venv .venv && pip install -r requirements.txt"
	}
	return "python -m venv .venv && pip install -e ."
}

func condaPkgsDir(env *Env) string {
	for _, cand := range []string{
		env.Getenv("CONDA_PKGS_DIRS"),
		filepath.Join(env.Home, "miniconda3", "pkgs"),
		filepath.Join(env.Home, "anaconda3", "pkgs"),
		filepath.Join(env.Home, "miniforge3", "pkgs"),
		filepath.Join(env.Home, "mambaforge", "pkgs"),
		filepath.Join(env.Home, ".conda", "pkgs"),
	} {
		if cand != "" && isDir(cand) {
			return cand
		}
	}
	return ""
}
