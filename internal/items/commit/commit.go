// Package commit is the commit catalog item: the title-only commit skill, its always-on
// attribution rules, the cheap commit-writer agent that drafts the title, and, for Claude, the
// commit guard hook and the settings that drop commit and PR attribution. It ports src/catalog.ts
// (the commit item) and src/commit.ts of the 0.26.0 CLI; the multi-line texts render from
// content/commit. The guard runs as `agi hook commit-guard`, so no .mjs file is written.
package commit

import (
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ID is the item's id (catalog.ts commit).
const ID = "commit"

// GuardHook is the hook that `agi hook` runs for the commit guard (commit.ts COMMIT_GUARD_FILE,
// without the .mjs file).
const GuardHook = "commit-guard"

// WriterDescription is the commit-writer agent's description (commit.ts WRITER_DESCRIPTION).
const WriterDescription = "Commit title writer on a cheap, low-thinking model. Reads the staged diff and recent history and replies with one title line for git commit. Never stages, commits or edits."

// WriterEffort is the commit writer's effort: titles are short pattern work, so always low
// (catalog.ts WRITER_EFFORT).
const WriterEffort = tiers.Effort("low")

// legacyBlock is the block that the standalone claude-commit-skill installer wrote; it is
// replaced in place (catalog.ts COMMIT_LEGACY_BLOCK).
var legacyBlock = [2]string{
	"<!-- BEGIN claude-commit-skill: managed by install.sh, edits inside this block are overwritten -->",
	"<!-- END claude-commit-skill -->",
}

func init() { catalog.Register(Item()) }

// writerAgent is the commit writer (catalog.ts WRITER_AGENT), with its body from
// content/commit/writer.md.tmpl (commit.ts WRITER_BODY).
func writerAgent() catalog.Agent {
	return catalog.Agent{
		Name:         content.CommitWriter,
		Description:  WriterDescription,
		Body:         content.MustRender("commit/writer.md.tmpl", nil),
		Effort:       WriterEffort,
		ClaudeTools:  []string{"Bash", "Read", "Grep", "Glob"},
		OpencodeDeny: []string{"edit", "task"},
		CodexSandbox: "read-only",
		PiTools:      []string{"read", "grep", "find", "ls", "bash"},
	}
}

type skillData struct{ Skill, Call, Model string }

// SkillMarkdown returns the commit skill for a runtime, naming the writer's model
// (commit.ts commitSkillMarkdown).
func SkillMarkdown(runtime tiers.Runtime, writerModel string) string {
	return content.MustRender("commit/skill.md.tmpl", skillData{
		Skill: content.CommitSkill, Call: content.Call(runtime, content.CommitWriter), Model: writerModel,
	})
}

type blockData struct{ Skill, Writer string }

// InstructionsBlock returns the always-on block; runtimes that share one file (a project's
// AGENTS.md) are all named (commit.ts commitInstructionsBlock).
func InstructionsBlock(runtimes []tiers.Runtime) string {
	writer := ""
	if len(runtimes) == 1 {
		writer = content.Call(runtimes[0], content.CommitWriter)
	} else {
		parts := make([]string, len(runtimes))
		for i, r := range runtimes {
			parts[i] = tiers.RuntimeLabels[r] + ": " + content.Call(r, content.CommitWriter)
		}
		writer = "the `" + content.CommitWriter + "` agent (" + strings.Join(parts, "; ") + ")"
	}
	return content.MustRender("commit/block.md.tmpl", blockData{Skill: content.CommitSkill, Writer: writer})
}

// guardOps is Claude only: the commit guard hook and the settings that drop commit and PR
// attribution (catalog.ts commitGuardOps). The hook entry is exec form; the app writes the
// shim it calls.
func guardOps(ctx catalog.Context, project string) []manifest.Op {
	dir := ctx.Paths.ClaudeDir()
	scope := hookcmd.ScopeUser
	if project != "" {
		dir = filepath.Join(project, ".claude")
		scope = hookcmd.ScopeProject
	}
	settings := filepath.Join(dir, "settings.json")
	set := func(label string, value *jsonc.Value, pointer ...string) manifest.Op {
		return manifest.Op{
			Kind: manifest.KindJSONSet, Runtime: tiers.Claude, Component: "catalog",
			Path: settings, Pointer: pointer, Value: value, Label: label,
		}
	}
	hook := hookcmd.Hook{
		Runtime: tiers.Claude, Component: "catalog", Settings: settings,
		Event: "PreToolUse", Matcher: "Bash", Name: GuardHook, Scope: scope,
	}.Op(ctx.Paths)
	// The TypeScript label, so status and install lines read the same.
	hook.Label = "PreToolUse hook (Bash) commit guard"
	var ops []manifest.Op
	if hookcmd.Implemented(GuardHook) {
		ops = append(ops, hook)
	}
	return append(ops,
		set(`attribution.commit = ""`, jsonc.NewString(""), "attribution", "commit"),
		set(`attribution.pr = ""`, jsonc.NewString(""), "attribution", "pr"),
		set("includeCoAuthoredBy = false", jsonc.NewBool(false), "includeCoAuthoredBy"),
	)
}

// Item returns the commit catalog item.
func Item() catalog.Item {
	return catalog.Item{
		ID:          ID,
		Title:       "Commit titles",
		Description: "title-only commit skill, no-AI-attribution rules, a cheap low-thinking commit-writer agent that drafts the title, and a Claude commit guard",
		Ops: func(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
			tm := ctx.Config.Tiers[runtime]
			where := catalog.LayoutFor(ctx.Paths, runtime, entry.Project)
			agentPath, agentContent := catalog.RenderAgent(runtime, where.Agents, tm, writerAgent())
			model := catalog.ModelName(runtime, tm, WriterEffort, "")
			var sharing []tiers.Runtime
			for _, r := range entry.Runtimes {
				if catalog.LayoutFor(ctx.Paths, r, entry.Project).Instructions == where.Instructions {
					sharing = append(sharing, r)
				}
			}
			ops := []manifest.Op{
				{
					Kind: manifest.KindFile, Runtime: runtime, Component: "catalog",
					Path:    filepath.Join(where.Skills, content.CommitSkill, "SKILL.md"),
					Content: SkillMarkdown(runtime, model),
					Label:   "commit skill " + content.CommitSkill,
				},
				{
					Kind: manifest.KindFile, Runtime: runtime, Component: "catalog",
					Path: agentPath, Content: agentContent,
					Label: "commit agent " + content.CommitWriter + " (" + model + ")",
				},
				{
					Kind: manifest.KindBlock, Runtime: runtime, Component: "catalog",
					Path:    where.Instructions,
					Content: InstructionsBlock(sharing),
					Markers: manifest.Markers{catalog.BlockMarkers(ID, false), legacyBlock},
					Label:   "commit instructions block",
				},
			}
			if runtime == tiers.Claude {
				ops = append(ops, guardOps(ctx, entry.Project)...)
			}
			return ops
		},
	}
}

// Outputs lists every text the commit item renders from content/commit.
func Outputs() []content.Output {
	return []content.Output{
		{Kind: content.KindSkill, Name: content.CommitSkill, Template: "commit/skill.md.tmpl"},
		{Kind: content.KindBlock, Name: ID, Template: "commit/block.md.tmpl"},
		{Kind: content.KindAgent, Name: content.CommitWriter, Template: "commit/writer.md.tmpl"},
	}
}
