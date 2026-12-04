// Package runtimes turns the saved configuration into the file operations of the model
// ladder for each runtime: ladder agents, routing skill, instructions block, read guard and
// review models. It ports src/runtimes.ts of the 0.26.0 CLI and registers the "model-ladder"
// catalog item (src/catalog.ts modelLadder).
//
// The read-guard component deviates from TypeScript by decision (docs/windows.md, "Hook shell,
// entry form and the fixed shim"): no read-guard.mjs is written; the hook entry calls the
// fixed shim in exec form.
package runtimes

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Components says which components mean something for each runtime (RUNTIME_COMPONENTS).
var Components = map[tiers.Runtime][]string{
	tiers.Claude:   {"agents", "skill", "instructions", "read-guard", "review-models"},
	tiers.OpenCode: {"agents", "skill", "instructions", "review-models"},
	tiers.Codex:    {"agents", "skill", "instructions"},
	tiers.Pi:       {"agents", "skill", "instructions", "review-models"},
}

// Item is the model ladder catalog item. Its parts, rungs and models are the top-level ladder
// settings of the saved configuration, so it has no settings of its own.
var Item = catalog.Item{
	ID:          config.LadderItem,
	Title:       "Model ladder",
	Description: "Route reads and edits to the cheapest capable model (fast → balanced → deep): ladder agents, skill, instructions, read guard, review models.",
	UserOnly:    true,
	Ops:         Ops,
}

func init() { catalog.Register(Item) }

// OpencodeConfigPath is opencode.jsonc when the directory has one, else opencode.json
// (opencodeConfigPath).
func OpencodeConfigPath(dir string) string {
	commented := filepath.Join(dir, "opencode.jsonc")
	if _, err := os.Stat(commented); err == nil {
		return commented
	}
	return filepath.Join(dir, "opencode.json")
}

func runtimeDir(ctx catalog.Context, runtime tiers.Runtime) string {
	return ctx.Paths.RuntimeDir(runtime)
}

func skillPath(ctx catalog.Context, runtime tiers.Runtime) string {
	return filepath.Join(runtimeDir(ctx, runtime), "skills", content.SkillName, "SKILL.md")
}

func instructionsPath(ctx catalog.Context, runtime tiers.Runtime) string {
	return catalog.LayoutFor(ctx.Paths, runtime, "").Instructions
}

// sessionLabel is a rung's model for a label: the model, or the session model and its effort.
func sessionLabel(tm tiers.TierModel) string {
	if tm.Model != "" {
		return tm.Model
	}
	return "session model, " + string(tm.Effort)
}

// Ops is all operations for one runtime and the selected components, in apply order
// (runtimeOps).
func Ops(ctx catalog.Context, _ config.Entry, runtime tiers.Runtime) []manifest.Op {
	cfg := ctx.Config
	var wanted []string
	for _, c := range cfg.Components {
		if slices.Contains(Components[runtime], c) {
			wanted = append(wanted, c)
		}
	}
	has := func(c string) bool { return slices.Contains(wanted, c) }
	tm := cfg.Tiers[runtime]
	var out []manifest.Op
	if has("agents") {
		for _, role := range tiers.Roles {
			for _, tier := range tiers.Tiers {
				path, text := agentFile(ctx, runtime, role, tier, tm)
				out = append(out, manifest.Op{
					Kind:      manifest.KindFile,
					Runtime:   runtime,
					Component: "agents",
					Path:      path,
					Content:   text,
					Label:     tiers.AgentName(role, tier) + " (" + sessionLabel(tm[tier]) + ")",
				})
			}
		}
		path, text := orchestratorFile(ctx, runtime, tm)
		out = append(out, manifest.Op{
			Kind:      manifest.KindFile,
			Runtime:   runtime,
			Component: "agents",
			Path:      path,
			Content:   text,
			Label:     tiers.Orchestrator + " (" + sessionLabel(tm[tiers.Deep]) + ")",
		})
	}
	if has("skill") {
		out = append(out, manifest.Op{
			Kind:      manifest.KindFile,
			Runtime:   runtime,
			Component: "skill",
			Path:      skillPath(ctx, runtime),
			Content:   content.SkillMarkdown(runtime, content.LadderModels(runtime, tm), cfg.MinLines),
			Label:     "skill " + content.SkillName,
		})
	}
	if has("instructions") {
		out = append(out, manifest.Op{
			Kind:      manifest.KindBlock,
			Runtime:   runtime,
			Component: "instructions",
			Path:      instructionsPath(ctx, runtime),
			Content:   content.InstructionsBlock(runtime, cfg.MinLines),
			Label:     "instructions block",
		})
	}
	if has("read-guard") && runtime == tiers.Claude {
		out = append(out, readGuardOps(ctx)...)
	}
	if has("review-models") {
		out = append(out, reviewOps(ctx, runtime)...)
	}
	return out
}

// readGuardOps is the Claude read guard: the PreToolUse hook entry, which runs inside agi
// instead of a hook script, and the env var carrying the line threshold.
func readGuardOps(ctx catalog.Context) []manifest.Op {
	settings := filepath.Join(ctx.Paths.ClaudeDir(), "settings.json")
	hook := hookcmd.Hook{
		Runtime:   tiers.Claude,
		Component: "read-guard",
		Settings:  settings,
		Event:     "PreToolUse",
		Matcher:   "Read|Bash",
		Name:      "read-guard",
		Scope:     hookcmd.ScopeUser,
	}.Op(ctx.Paths)
	hook.Label = "PreToolUse hook (Read|Bash)"
	minLines := strconv.Itoa(ctx.Config.MinLines)
	return []manifest.Op{hook, {
		Kind:      manifest.KindJSONSet,
		Runtime:   tiers.Claude,
		Component: "read-guard",
		Path:      settings,
		Pointer:   []string{"env", "AGENT_CONFIG_MIN_LINES"},
		Value:     jsonc.NewString(minLines),
		Label:     "env AGENT_CONFIG_MIN_LINES=" + minLines,
	}}
}
