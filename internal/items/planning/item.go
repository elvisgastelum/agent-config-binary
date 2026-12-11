package planning

import (
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// claudeT3Tool is Claude's name for a T3 Code tool, as a hook matcher sees it (t3.ts
// claudeT3Tool).
func claudeT3Tool(tool string) string { return "mcp__" + content.T3Server + "__" + tool }

// exactToolMatcher is a hook matcher that matches exactly these tool names. Claude Code reads a
// matcher with a `-` (as in `t3-code`) as a regex, so it is anchored (t3.ts exactToolMatcher).
func exactToolMatcher(tools []string) string { return "^(?:" + strings.Join(tools, "|") + ")$" }

// PlanningGuardMatcher is the tools the planning guard hook runs for, the T3 Code tools that
// start work elsewhere too (planning.ts PLANNING_GUARD_MATCHER).
var PlanningGuardMatcher = func() string {
	tools := []string{"Write", "Edit", "MultiEdit", "NotebookEdit", "Bash"}
	tools = append(tools, content.WindowsShellTools()...)
	tools = append(tools, "Agent", "Task")
	for _, t := range content.T3LaunchTools() {
		tools = append(tools, claudeT3Tool(t))
	}
	return exactToolMatcher(tools)
}()

// actionCommand is how the user runs a manual action: a slash command, or Codex's explicit
// `$skill` mention (continue.ts actionCommand).
func actionCommand(runtime tiers.Runtime, name string) string {
	if runtime == tiers.Codex {
		return "$" + name
	}
	return "/" + name
}

// jsonString is JSON.stringify of a string.
func jsonString(s string) string { return jsonc.Marshal(jsonc.NewString(s)) }

// actionFrontmatter is the frontmatter for the file each runtime reads; every one keeps the
// action manual-only (continue.ts actionFrontmatter).
func actionFrontmatter(runtime tiers.Runtime, name, summary, argumentHint string) string {
	desc := jsonString(summary + " Manual action only, run with " + actionCommand(runtime, name) + ".")
	hint := "argument-hint: " + jsonString(argumentHint)
	switch runtime {
	case tiers.Claude:
		return "---\nname: " + name + "\ndescription: " + desc + "\n" + hint + "\ndisable-model-invocation: true\n---"
	case tiers.Codex:
		// Implicit invocation is turned off in agents/openai.yaml beside this file.
		return "---\nname: " + name + "\ndescription: " + desc + "\n---"
	case tiers.OpenCode:
		return "---\ndescription: " + desc + "\n---"
	case tiers.Pi:
		return "---\ndescription: " + desc + "\n" + hint + "\n---"
	}
	return ""
}

// codexPolicy turns implicit invocation off: an explicit `$planning` still works, but Codex
// never picks the skill on its own (continue.ts CODEX_POLICY).
const codexPolicy = "policy:\n  allow_implicit_invocation: false\n"

// actionOps is where each runtime reads a manual-only action: a Claude skill that the model
// never invokes, an OpenCode command, a Codex skill with implicit invocation off, a Pi prompt
// template (catalog.ts actionOps).
func actionOps(p paths.Paths, runtime tiers.Runtime, project, name, text, label string) []manifest.Op {
	base := manifest.Op{Kind: manifest.KindFile, Runtime: runtime, Component: "catalog", Label: label + " action"}
	file := func(path, body string) manifest.Op {
		op := base
		op.Path, op.Content = path, body
		return op
	}
	skill := filepath.Join(catalog.LayoutFor(p, runtime, project).Skills, name)
	switch runtime {
	case tiers.Claude:
		return []manifest.Op{file(filepath.Join(skill, "SKILL.md"), text)}
	case tiers.OpenCode:
		dir := p.OpencodeDir()
		if project != "" {
			dir = filepath.Join(project, ".opencode")
		}
		return []manifest.Op{file(filepath.Join(dir, "commands", name+".md"), text)}
	case tiers.Codex:
		policy := file(filepath.Join(skill, "agents", "openai.yaml"), codexPolicy)
		policy.Label = label + " action policy (explicit invocation only)"
		return []manifest.Op{file(filepath.Join(skill, "SKILL.md"), text), policy}
	case tiers.Pi:
		dir := p.PiDir()
		if project != "" {
			dir = filepath.Join(project, ".pi")
		}
		return []manifest.Op{file(filepath.Join(dir, "prompts", name+".md"), text)}
	}
	return nil
}

// What the planner agents may use: read the repository and run commands, never edit it
// (catalog.ts PLANNER_CLAUDE_TOOLS, PLANNER_OPENCODE_DENY, PLANNER_PI_TOOLS).
var (
	plannerClaudeTools  = []string{"Read", "Grep", "Glob", "Bash"}
	plannerOpencodeDeny = []string{"edit", "task"}
	plannerPiTools      = []string{"read", "grep", "find", "ls", "bash"}
)

// planningGuardOps is Claude only: the guard that keeps a /planning run to planning (no writes
// outside .plans/). The hook runs `agi hook planning-guard`, so no script file is installed
// (catalog.ts planningGuardOps).
func planningGuardOps(p paths.Paths, project string) []manifest.Op {
	if !hookcmd.Implemented(PlanningGuardName) {
		return nil
	}
	dir, scope := p.ClaudeDir(), hookcmd.ScopeUser
	if project != "" {
		dir, scope = filepath.Join(project, ".claude"), hookcmd.ScopeProject
	}
	op := hookcmd.Hook{
		Runtime: tiers.Claude, Component: "catalog", Settings: filepath.Join(dir, "settings.json"),
		Event: "PreToolUse", Matcher: PlanningGuardMatcher, Name: PlanningGuardName, Scope: scope,
	}.Op(p)
	op.Label = "PreToolUse hook (" + PlanningGuardMatcher + ") planning guard"
	return []manifest.Op{op}
}

// planningOps plans the item's edits for one entry and runtime (catalog.ts planningOps).
func planningOps(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
	project := entry.Project
	tm := ctx.Config.Tiers[runtime]
	models := content.Models{
		Fast:     catalog.ModelName(runtime, tm, "", tiers.Fast),
		Balanced: catalog.ModelName(runtime, tm, tm[tiers.Balanced].Effort, tiers.Balanced),
		Deep:     catalog.ModelName(runtime, tm, tm[tiers.Deep].Effort, tiers.Deep),
	}
	text := catalog.Compose(ctx, Planning, project, runtime, PlanningMarkdown(runtime, models))
	ops := actionOps(ctx.Paths, runtime, project, Planning, text, Planning)
	layout := catalog.LayoutFor(ctx.Paths, runtime, project)
	for _, tier := range tiers.Tiers {
		name := PlannerName(tier)
		path, agent := catalog.RenderAgent(runtime, layout.Agents, tm, catalog.Agent{
			Name:         name,
			Description:  PlannerDescription(tier, tm[tier].Model),
			Body:         PlannerBody(tier),
			Tier:         tier,
			ClaudeTools:  plannerClaudeTools,
			OpencodeDeny: plannerOpencodeDeny,
			CodexSandbox: "workspace-write",
			PiTools:      plannerPiTools,
		})
		ops = append(ops, manifest.Op{
			Kind: manifest.KindFile, Runtime: runtime, Component: "catalog", Path: path, Content: agent,
			Label: "planning agent " + name + " (" + catalog.ModelName(runtime, tm, tm[tier].Effort, tier) + ")",
		})
	}
	// Runtime-neutral text, so runtimes that share this file (AGENTS.md in a project) write one block.
	ops = append(ops, manifest.Op{
		Kind: manifest.KindBlock, Runtime: runtime, Component: "catalog", Path: layout.Instructions,
		Content: PlanningInstructionsBlock, Markers: manifest.Markers{catalog.BlockMarkers(Planning, false)},
		Label: "planning instructions block",
	})
	if runtime == tiers.Claude {
		ops = append(ops, planningGuardOps(ctx.Paths, project)...)
	}
	return ops
}

// Item returns the planning catalog item (catalog.ts planningItem). It is not registered here:
// the catalog wiring registers it.
func Item() catalog.Item {
	return catalog.Item{
		ID:          Planning,
		Title:       "Plan work with you",
		Description: "manual /planning action that interviews you about a project, epic, feature, fix or ticket, finds gaps and red flags on the deep rung, keeps the plan in a SQLite store under .plans and writes Kaneo epics in parallel waves when kaneo is installed, and installs the planner-fast, planner-balanced and planner-deep agents, one per rung, and an always-on instructions block saying planning reports do not authorize changes",
		Discover:    func(paths.Paths) map[string]string { return map[string]string{} },
		Ops:         planningOps,
	}
}
