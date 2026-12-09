package module

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Matthew-Eucaristo/decruft/internal/item"
)

// Agents: what AI coding agents keep on disk. It is conversation history
// and app state, removed only through each agent's own setting, command or
// UI, so decruft shows the size and that way and never acts.
func Agents() Module {
	return Module{ID: "agents", Name: "AI agents", Scan: scanAgents}
}

type agentData struct {
	kind, name, path string
	how, note        string
	explain, why     string // default: conversation history
	none             bool   // no documented cleanup at all
}

func scanAgents(_ context.Context, env *Env) Result {
	var r Result
	for _, a := range agentPaths(env) {
		if a.explain == "" {
			a.explain = "An AI agent's sessions and state: your history with it, not a cache."
			a.why = "conversation history; only the agent's own setting, command or app removes it"
		}
		it, ok := build(env, spec{
			source: "agents", category: item.Agents, kind: a.kind, name: a.name, path: a.path,
			level: item.Protected, explain: a.explain,
		})
		if !ok {
			continue
		}
		it.Action = item.Action{Kind: item.Manual, How: a.how}
		if a.none {
			it.Action.Kind = item.None
		}
		it.Add("agent_data", item.Protected, a.why)
		it.Note = joinNote(it.Note, a.note)
		r.Items = append(r.Items, it)
	}
	return r
}

func agentPaths(env *Env) []agentData {
	or := func(v, def string) string {
		if d := env.Getenv(v); d != "" {
			return d
		}
		return def
	}
	claude := or("CLAUDE_CONFIG_DIR", filepath.Join(env.Home, ".claude"))
	dataHome := or("XDG_DATA_HOME", filepath.Join(env.Home, ".local", "share"))
	out := []agentData{{
		kind: "claude-code-transcripts", name: "Claude Code transcripts", path: filepath.Join(claude, "projects"),
		how:  "Claude Code deletes transcripts older than cleanupPeriodDays (in " + filepath.Join(claude, "settings.json") + "); `claude purge <project>` deletes one project's transcripts, memory and settings",
		note: claudeRetention(filepath.Join(claude, "settings.json")),
	}, {
		kind: "codex-sessions", name: "Codex sessions", path: filepath.Join(or("CODEX_HOME", filepath.Join(env.Home, ".codex")), "sessions"),
		how: "`codex delete <session>` or `codex archive <session>`; Codex has no retention setting",
	}, {
		kind: "gemini-sessions", name: "Gemini CLI sessions", path: filepath.Join(env.Home, ".gemini", "tmp"),
		how: "Gemini CLI deletes sessions older than general.sessionRetention.maxAge (default 30d) in ~/.gemini/settings.json; `gemini --delete-session <n>` deletes one",
	}, {
		kind: "copilot-sessions", name: "Copilot CLI sessions", path: filepath.Join(or("COPILOT_HOME", filepath.Join(env.Home, ".copilot")), "session-state"),
		how: "delete sessions with /session in Copilot CLI",
	}, {
		kind: "opencode-data", name: "opencode sessions", path: filepath.Join(dataHome, "opencode"),
		how: "`opencode session delete <id>`; opencode prunes old data itself",
	}, {
		kind: "kilo-data", name: "Kilo sessions", path: filepath.Join(dataHome, "kilo"),
		how: "Kilo › Settings › automatic session cleanup",
	}, {
		kind: "continue-sessions", name: "Continue sessions", path: filepath.Join(or("CONTINUE_GLOBAL_DIR", filepath.Join(env.Home, ".continue")), "sessions"),
		how: "delete sessions from Continue's history",
	}, {
		kind: "windsurf-cascade", name: "Windsurf Cascade conversations", path: filepath.Join(env.Home, ".codeium", "windsurf", "cascade"),
		how: "delete conversations from Windsurf's Cascade history",
	}, {
		kind: "devin-data", name: "Devin CLI state & sessions", path: filepath.Join(dataHome, "devin"),
		how: "managed by Devin CLI / Devin Desktop; inspect before removing",
	}, {
		kind: "devin-app", name: "Devin Desktop app data", path: userDataDir(env, "Devin"),
		how: "managed by Devin Desktop; inspect before removing",
	}}
	for _, ed := range editors(env) {
		for _, ext := range []struct{ id, name, how string }{
			{"saoudrizwan.claude-dev", "Cline", "Cline › History: delete tasks"},
			{"rooveterinaryinc.roo-cline", "Roo Code", "Roo Code › History: delete tasks"},
			{"kilocode.kilo-code", "Kilo Code", "Kilo Code › Settings › Auto Cleanup, or delete tasks in its History"},
		} {
			out = append(out, agentData{
				kind: "editor-agent-tasks", name: ext.name + " tasks (" + ed.name + ")",
				path: filepath.Join(ed.dir, "User", "globalStorage", ext.id, "tasks"), how: ext.how,
			})
		}
	}
	if app := claudeApp(env); app != "" {
		out = append(out, agentData{
			kind: "claude-app-scratch", name: "Claude app scratch workspaces", path: filepath.Join(app, "scratch-workspaces"),
			how:     "Claude › Settings › Manage Storage deletes inactive sessions; their scratch folders go about a week later",
			explain: "The working folders of Claude app sessions: files the sessions made.",
			why:     "a session's files; the Claude app removes them after the session is deleted",
		}, agentData{
			kind: "claude-app-vm", name: "Claude app VM bundle", path: filepath.Join(app, "vm_bundles"),
			how: "managed by the Claude app, which documents no cleanup for it", none: true,
			explain: "The virtual machine image the Claude app runs agent sessions in.",
			why:     "the Claude app manages it while it runs",
		})
	}
	return out
}

// claudeRetention describes how long Claude Code keeps transcripts.
func claudeRetention(settings string) string {
	var s struct {
		Days *int `json:"cleanupPeriodDays"`
	}
	if b, err := os.ReadFile(settings); err == nil && json.Unmarshal(b, &s) == nil && s.Days != nil {
		return fmt.Sprintf("kept %d days (cleanupPeriodDays)", *s.Days)
	}
	return "kept 30 days (the default cleanupPeriodDays)"
}

type editor struct{ name, dir string }

// editors are the VS Code family's user-data folders, where agent
// extensions keep their tasks.
func editors(env *Env) []editor {
	base := filepath.Join(env.Home, ".config")
	switch env.OS {
	case "darwin":
		base = filepath.Join(env.Home, "Library", "Application Support")
	case "windows":
		base = env.Getenv("APPDATA")
	}
	if base == "" {
		return nil
	}
	var out []editor
	for _, n := range []string{"Code", "Code - Insiders", "VSCodium", "Cursor", "Windsurf"} {
		out = append(out, editor{n, filepath.Join(base, n)})
	}
	return out
}

func claudeApp(env *Env) string {
	switch env.OS {
	case "darwin":
		return filepath.Join(env.Home, "Library", "Application Support", "Claude")
	case "windows":
		if d := env.Getenv("APPDATA"); d != "" {
			return filepath.Join(d, "Claude")
		}
	}
	return ""
}
