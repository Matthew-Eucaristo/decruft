package module

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/Matthew-Eucaristo/decruft/internal/format"
	"github.com/Matthew-Eucaristo/decruft/internal/item"
	"github.com/Matthew-Eucaristo/decruft/internal/procs"
	"github.com/Matthew-Eucaristo/decruft/internal/workspace"
)

func Worktrees() Module {
	return Module{ID: "worktrees", Name: "Git worktrees", Scan: scanWorktrees}
}

func scanWorktrees(ctx context.Context, env *Env) Result {
	var r Result
	if env.Workspace == nil {
		return r
	}
	now := env.Clock()
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	trees := env.Workspace.Worktrees
	if env.CheckPath != "" {
		wt := workspace.InspectWorktree(ctx, env.CheckPath)
		if wt == nil {
			return r
		}
		trees = []*workspace.Worktree{wt}
	}
	for _, wt := range trees {
		wg.Add(1)
		sem <- struct{}{}
		go func(wt *workspace.Worktree) {
			defer func() { <-sem; wg.Done() }()
			explain := "A linked git worktree of " + wt.RepoName + "."
			if wt.AgentOwner != "" {
				explain = "A linked git worktree of " + wt.RepoName + " made by " + wt.AgentOwner + "."
			}
			it, ok := build(env, spec{
				source: "worktrees", category: item.Worktrees, kind: "git-worktree",
				name: wt.RepoName + " · " + wt.Name, path: wt.Path,
				level:   item.Review,
				explain: explain,
				regen:   "git worktree add (rescue bundle saved inside Trashed folder)",
			}, wt.MainRepo, wt.HeadSHA, fmt.Sprint(wt.DirtyCount), fmt.Sprint(wt.UnpushedCommits), fmt.Sprint(wt.Locked))
			if !ok {
				return
			}
			it.Action = item.Action{
				Kind: item.Retire,
				Retire: &item.RetireSpec{
					MainRepo: wt.MainRepo,
					HeadSHA:  wt.HeadSHA,
					Branch:   wt.Branch,
				},
			}

			if wt.Branch != "" && wt.Branch != "HEAD" {
				it.Note = joinNote(it.Note, "branch "+wt.Branch)
			}
			if !wt.LastCommit.IsZero() {
				it.Note = joinNote(it.Note, "last commit "+format.Ago(wt.LastCommit, now))
			}

			if wt.Locked {
				reason := "worktree is locked by git"
				if wt.LockReason != "" {
					reason += " (" + wt.LockReason + ")"
				}
				it.Add("worktree_locked", item.Protected, reason)
				it.Action = item.Action{Kind: item.Manual, How: "git worktree unlock " + wt.Path + " && git worktree remove " + wt.Path}
			}
			if wt.DirtyCount > 0 {
				it.Add("dirty_worktree", item.Protected, fmt.Sprintf("%d uncommitted change(s)", wt.DirtyCount))
				it.Action = item.Action{Kind: item.Manual, How: "commit or stash changes, then run `git worktree remove " + filepath.Base(wt.Path) + "`"}
			}
			if wt.UnpushedCommits > 0 {
				it.Add("unpushed_commits", item.Review, fmt.Sprintf("%d commit(s) not on any remote; rescue bundle is saved before moving to Trash", wt.UnpushedCommits))
			}
			if !wt.HasRemote {
				it.Add("no_remote", item.Review, "repository has no remote; rescue bundle is saved before moving to Trash")
			}
			if !wt.LastCommit.IsZero() && now.Sub(wt.LastCommit) <= 7*24*time.Hour {
				it.Add("recent_worktree", item.Review, "changed in the last 7 days; an agent session may still resume in it")
			}
			if ps := env.ProcsInside(wt.Path); len(ps) > 0 {
				it.Add("worktree_live", item.Live, "working directory of "+procs.FormatList(ps, 4))
			}
			mu.Lock()
			r.Items = append(r.Items, it)
			mu.Unlock()
		}(wt)
	}
	wg.Wait()
	return r
}
