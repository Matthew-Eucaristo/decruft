package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/pathx"
)

type Worktree struct {
	Name            string
	RepoName        string
	Path            string
	RealPath        string
	MainRepo        string
	Branch          string
	AgentOwner      string
	DirtyCount      int
	UnpushedCommits int
	HasRemote       bool
	LastCommit      time.Time
	HeadSHA         string
	Locked          bool
	LockReason      string
}

func (idx *Index) IsGitTracked(ctx context.Context, gitRoot, absPath string) bool {
	if gitRoot == "" || absPath == "" {
		return true
	}
	rel, err := filepath.Rel(gitRoot, absPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		return true
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "-C", gitRoot, "--literal-pathspecs", "ls-files", "--", filepath.ToSlash(rel)).Output()
	return err != nil || len(out) > 0
}

func enrichGitRecency(ctx context.Context, projects []*Project) {
	if _, err := exec.LookPath("git"); err != nil {
		return
	}
	roots := map[string][]*Project{}
	for _, p := range projects {
		if p.GitRoot != "" {
			roots[p.GitRoot] = append(roots[p.GitRoot], p)
		}
	}
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for gr, ps := range roots {
		wg.Add(1)
		sem <- struct{}{}
		go func(root string, list []*Project) {
			defer func() { <-sem; wg.Done() }()
			t := gitLastCommit(ctx, root)
			if t.IsZero() {
				return
			}
			for _, p := range list {
				if t.After(p.LastActive) {
					p.LastActive = t
				}
			}
		}(gr, ps)
	}
	wg.Wait()
}

func gitLastCommit(ctx context.Context, dir string) time.Time {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "-C", dir, "log", "-1", "--format=%ct").Output()
	if err != nil {
		return time.Time{}
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil || sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

func inspectWorktrees(ctx context.Context, worktreeFiles, mainRepos []string) []*Worktree {
	if _, err := exec.LookPath("git"); err != nil {
		return nil
	}
	seen := map[string]bool{}
	var candidates []string
	addCand := func(p string) {
		r := pathx.Real(p)
		if !seen[r] && isDir(p) {
			seen[r] = true
			candidates = append(candidates, p)
		}
	}
	for _, p := range worktreeFiles {
		addCand(p)
	}
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	linked := make([][]string, len(mainRepos))
	for i, repo := range mainRepos {
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			linked[i] = listLinkedWorktrees(ctx, repo)
		}()
	}
	wg.Wait()
	for _, paths := range linked {
		for _, wt := range paths {
			addCand(wt)
		}
	}
	var mu sync.Mutex
	var out []*Worktree
	for _, dir := range candidates {
		wg.Add(1)
		sem <- struct{}{}
		go func(wtDir string) {
			defer func() { <-sem; wg.Done() }()
			if wt := InspectWorktree(ctx, wtDir); wt != nil {
				mu.Lock()
				out = append(out, wt)
				mu.Unlock()
			}
		}(dir)
	}
	wg.Wait()
	return out
}

func listLinkedWorktrees(ctx context.Context, repo string) []string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "-C", repo, "worktree", "list", "--porcelain").Output()
	if err != nil {
		return nil
	}
	realRepo := pathx.Real(repo)
	var wts []string
	for _, line := range strings.Split(string(out), "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok {
			p = strings.TrimSpace(p)
			if p != "" && !pathx.Same(pathx.Real(p), realRepo) && isDir(p) {
				wts = append(wts, p)
			}
		}
	}
	return wts
}

func InspectWorktree(ctx context.Context, dir string) *Worktree {
	gitFile := filepath.Join(dir, ".git")
	fi, err := os.Lstat(gitFile)
	if err != nil || fi.IsDir() {
		return nil
	}
	b, err := readSmall(gitFile)
	if err != nil {
		return nil
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(b), "gitdir:")
	if !ok {
		return nil
	}
	gitdir = strings.TrimSpace(gitdir)
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	gitdir = filepath.Clean(gitdir)
	if !strings.Contains(filepath.ToSlash(gitdir), "/worktrees/") {
		return nil
	}

	commonGit := filepath.Dir(filepath.Dir(gitdir))
	mainRepo := filepath.Dir(commonGit)
	if !isDir(mainRepo) {
		return nil
	}

	wt := &Worktree{
		Name:       filepath.Base(dir),
		RepoName:   filepath.Base(mainRepo),
		Path:       dir,
		RealPath:   pathx.Real(dir),
		MainRepo:   mainRepo,
		AgentOwner: detectWorktreeAgent(dir),
		LastCommit: gitLastCommit(ctx, dir),
	}

	if reason, err := readSmall(filepath.Join(gitdir, "locked")); err == nil {
		wt.Locked = true
		wt.LockReason = strings.TrimSpace(reason)
	} else if !os.IsNotExist(err) {
		return nil
	}

	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(cctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
		wt.Branch = strings.TrimSpace(string(out))
	} else {
		return nil
	}
	if out, err := exec.CommandContext(cctx, "git", "-C", dir, "rev-parse", "HEAD").Output(); err == nil {
		wt.HeadSHA = strings.TrimSpace(string(out))
	} else {
		return nil
	}
	if out, err := exec.CommandContext(cctx, "git", "--no-optional-locks", "-C", dir, "status", "--porcelain", "--untracked-files=normal", "--ignore-submodules=none").Output(); err == nil {
		for _, l := range strings.Split(string(out), "\n") {
			if strings.TrimSpace(l) != "" {
				wt.DirtyCount++
			}
		}
	} else {
		return nil
	}
	if out, err := exec.CommandContext(cctx, "git", "-C", dir, "remote").Output(); err == nil {
		wt.HasRemote = strings.TrimSpace(string(out)) != ""
	}
	if wt.HasRemote {
		if out, err := exec.CommandContext(cctx, "git", "-C", dir, "rev-list", "--count", "HEAD", "--not", "--remotes").Output(); err == nil {
			wt.UnpushedCommits, _ = strconv.Atoi(strings.TrimSpace(string(out)))
		}
	}
	return wt
}

func detectWorktreeAgent(dir string) string {
	low := strings.ToLower(filepath.ToSlash(dir))
	switch {
	case strings.Contains(low, "/.claude/worktrees/"):
		return "Claude Code"
	case strings.Contains(low, "/.codex/worktrees/"):
		return "Codex"
	case strings.Contains(low, "/.devin/") || strings.Contains(low, "/devin-worktrees/"):
		return "Devin"
	case strings.Contains(low, "/.cursor/worktrees/"):
		return "Cursor"
	case strings.Contains(low, "/conductor/"):
		return "Conductor"
	case strings.Contains(low, "/.worktrees/") || strings.Contains(low, "-worktrees/"):
		return "a worktree tool or agent"
	}
	return ""
}
