package runtimes

import (
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ReviewGitCommands are the read-only git commands a reviewer may run where the runtime can
// limit the shell.
var ReviewGitCommands = []string{"git diff", "git log", "git show", "git status"}

// ClaudeTools is each role's tools in Claude Code's names. Edits add Bash; reviewers need git
// to read the diff.
var ClaudeTools = map[tiers.Role][]string{
	tiers.RoleRead:     {"Read", "Grep", "Glob"},
	tiers.RoleExplore:  {"Read", "Grep", "Glob"},
	tiers.RoleResearch: {"WebSearch", "WebFetch", "Read", "Grep", "Glob"},
	tiers.RoleDesign:   {"Read", "Grep", "Glob", "WebFetch"},
	tiers.RoleUX:       {"Read", "Grep", "Glob", "WebFetch"},
	tiers.RoleEdit:     {"Read", "Edit", "Write", "Grep", "Glob", "Bash"},
	tiers.RoleReview:   {"Read", "Grep", "Glob", "Bash"},
}

// ClaudeMCPRoles lists the roles whose Claude agent keeps every tool the session has except
// the listed ones, instead of a tools list: designers and user-experience agents need the
// Figma and browser MCP tools, whose names depend on how each server is installed.
var ClaudeMCPRoles = map[tiers.Role][]string{
	tiers.RoleDesign: {"Bash", "Edit", "Write", "NotebookEdit"},
	tiers.RoleUX:     {"Bash", "Edit", "Write", "NotebookEdit"},
}

// ClaudeFigmaServers are the Figma MCP servers as Claude names them (plugin, standalone and
// the claude.ai connector), allowed for headless MCP roles.
var ClaudeFigmaServers = []string{"mcp__plugin_figma_figma", "mcp__figma", "mcp__claude_ai_Figma"}

// PiTools is each role's tools in Pi's names. Pi has no web tool and cannot limit bash:
// researchers and reviewers get it.
var PiTools = map[tiers.Role][]string{
	tiers.RoleRead:     {"read", "grep", "find", "ls"},
	tiers.RoleExplore:  {"read", "grep", "find", "ls"},
	tiers.RoleResearch: {"read", "grep", "find", "ls", "bash"},
	tiers.RoleDesign:   {"read", "grep", "find", "ls"},
	tiers.RoleUX:       {"read", "grep", "find", "ls"},
	tiers.RoleEdit:     {"read", "grep", "find", "ls", "edit", "write", "bash"},
	tiers.RoleReview:   {"read", "grep", "find", "ls", "bash"},
}

// ReadOnlyRole reports whether the role never writes; Codex runs it in its read-only sandbox.
func ReadOnlyRole(role tiers.Role) bool { return role != tiers.RoleEdit }

func quote(s string) string { return jsonc.Marshal(jsonc.NewString(s)) }

// opencodePermissions is OpenCode's permission lines for a role, under `permission:`.
func opencodePermissions(role tiers.Role) []string {
	switch role {
	case tiers.RoleReview:
		lines := []string{"  edit: deny", "  bash:", `    "*": deny`}
		// OpenCode turns `*` into `.*`, so `"git diff*"` would also allow `git difftool -x <cmd>`;
		// the bare command plus `"<command> *"` keeps the match on the word.
		for _, c := range ReviewGitCommands {
			lines = append(lines, `    "`+c+`": allow`, `    "`+c+` *": allow`)
		}
		return append(lines, "  task: deny")
	case tiers.RoleEdit:
		return []string{"  task: deny"}
	}
	return []string{"  edit: deny", "  bash: deny", "  task: deny"}
}

// frontmatter is the head of a Markdown agent: the fields, each as "key: value".
func frontmatter(fields ...string) []string {
	return append(append([]string{"---"}, fields...), "---", "")
}

// agentFile is the file of a ladder agent for a role and tier (agentFile).
func agentFile(ctx catalog.Context, runtime tiers.Runtime, role tiers.Role, tier tiers.Tier, tm tiers.TierMap) (path, text string) {
	name := tiers.AgentName(role, tier)
	model, effort := tm[tier].Model, tm[tier].Effort
	description := content.AgentDescription(role, tier, model)
	body := content.AgentBody(role, tier)
	dir := catalog.LayoutFor(ctx.Paths, runtime, "").Agents
	var lines []string
	switch runtime {
	case tiers.Claude:
		fields := []string{"name: " + name, "description: " + quote(description)}
		if model != "" {
			fields = append(fields, "model: "+model)
		}
		if denied, ok := ClaudeMCPRoles[role]; ok {
			fields = append(fields, "disallowedTools: "+strings.Join(denied, ", "))
		} else {
			fields = append(fields, "tools: "+strings.Join(ClaudeTools[role], ", "))
		}
		lines = append(frontmatter(fields...), body)
		path = filepath.Join(dir, name+".md")
	case tiers.OpenCode:
		fields := []string{"description: " + quote(description), "mode: subagent"}
		if model != "" {
			fields = append(fields, "model: "+model)
		}
		fields = append(fields, "permission:")
		fields = append(fields, opencodePermissions(role)...)
		lines = append(frontmatter(fields...), body)
		path = filepath.Join(dir, name+".md")
	case tiers.Codex:
		lines = []string{"name = " + quote(name), "description = " + quote(description)}
		if model != "" {
			lines = append(lines, "model = "+quote(model))
		}
		sandbox := "workspace-write"
		if ReadOnlyRole(role) {
			sandbox = "read-only"
		}
		lines = append(lines, "model_reasoning_effort = "+quote(string(effort)), "sandbox_mode = "+quote(sandbox))
		if role == tiers.RoleResearch {
			lines = append(lines, `web_search = "live"`)
		}
		lines = append(lines, "developer_instructions = "+catalog.TomlMultiline(body), "")
		path = filepath.Join(dir, name+".toml")
	case tiers.Pi:
		fields := []string{"name: " + name, "description: " + quote(description)}
		if model != "" {
			fields = append(fields, "model: "+model)
		}
		fields = append(fields, "thinking: "+string(effort), "tools:")
		for _, t := range PiTools[role] {
			fields = append(fields, "  - "+t)
		}
		lines = append(frontmatter(fields...), body)
		path = filepath.Join(dir, name+".md")
	}
	return path, strings.Join(lines, "\n")
}

// orchestratorFile is the file of the orchestrator, which runs on the deep rung with the
// runtime's full tool set so it can delegate (orchestratorFile).
func orchestratorFile(ctx catalog.Context, runtime tiers.Runtime, tm tiers.TierMap) (path, text string) {
	model, effort := tm[tiers.Deep].Model, tm[tiers.Deep].Effort
	description := content.OrchestratorDescription(model)
	body := content.OrchestratorBody(runtime, content.LadderModels(runtime, tm))
	dir := catalog.LayoutFor(ctx.Paths, runtime, "").Agents
	var lines []string
	switch runtime {
	case tiers.Claude:
		fields := []string{"name: " + tiers.Orchestrator, "description: " + quote(description)}
		if model != "" {
			fields = append(fields, "model: "+model)
		}
		lines = append(frontmatter(fields...), body)
		path = filepath.Join(dir, tiers.Orchestrator+".md")
	case tiers.OpenCode:
		fields := []string{"description: " + quote(description), "mode: subagent"}
		if model != "" {
			fields = append(fields, "model: "+model)
		}
		lines = append(frontmatter(fields...), body)
		path = filepath.Join(dir, tiers.Orchestrator+".md")
	case tiers.Codex:
		lines = []string{"name = " + quote(tiers.Orchestrator), "description = " + quote(description)}
		if model != "" {
			lines = append(lines, "model = "+quote(model))
		}
		lines = append(lines,
			"model_reasoning_effort = "+quote(string(effort)),
			`sandbox_mode = "workspace-write"`,
			"developer_instructions = "+catalog.TomlMultiline(body),
			"",
		)
		path = filepath.Join(dir, tiers.Orchestrator+".toml")
	case tiers.Pi:
		fields := []string{"name: " + tiers.Orchestrator, "description: " + quote(description)}
		if model != "" {
			fields = append(fields, "model: "+model)
		}
		fields = append(fields, "thinking: "+string(effort))
		lines = append(frontmatter(fields...), body)
		path = filepath.Join(dir, tiers.Orchestrator+".md")
	}
	return path, strings.Join(lines, "\n")
}
