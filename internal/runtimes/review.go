package runtimes

import (
	"path/filepath"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// reviewOps sets the model of each Gentle AI review agent where the runtime lets this tool do
// it (reviewOps): Claude and OpenCode set the model, Pi also the thinking level, Codex nothing.
func reviewOps(ctx catalog.Context, runtime tiers.Runtime) []manifest.Op {
	cfg := ctx.Config
	tm := cfg.Tiers[runtime]
	var out []manifest.Op
	base := manifest.Op{Runtime: runtime, Component: "review-models"}
	frontmatterOp := func(path, key, value, label string) manifest.Op {
		op := base
		op.Kind, op.Path, op.Key, op.FrontmatterValue, op.Label = manifest.KindFrontmatter, path, key, value, label
		return op
	}
	jsonSet := func(path string, pointer []string, value, label string) manifest.Op {
		op := base
		op.Kind, op.Path, op.Pointer, op.Value, op.RequireParent, op.Label = manifest.KindJSONSet, path, pointer, jsonc.NewString(value), true, label
		return op
	}
	for _, lens := range tiers.ReviewLenses {
		rung := cfg.ReviewTiers[lens]
		model, effort := tm[rung].Model, string(tm[rung].Effort)
		shown := model
		if shown == "" {
			shown = "session model"
		}
		label := string(lens) + " → " + string(rung) + " (" + shown + ")"
		switch runtime {
		case tiers.Claude:
			if model != "" {
				out = append(out, frontmatterOp(filepath.Join(ctx.Paths.ClaudeDir(), "agents", string(lens)+".md"), "model", model, label))
			}
		case tiers.OpenCode:
			if model != "" {
				out = append(out, jsonSet(OpencodeConfigPath(ctx.Paths.OpencodeDir()), []string{"agent", string(lens), "model"}, model, label))
			}
		case tiers.Pi:
			piDir := ctx.Paths.PiDir()
			agentPath := filepath.Join(piDir, "agents", string(lens)+".md")
			modelsPath := filepath.Join(filepath.Dir(piDir), "gentle-ai", "models.json")
			profilesPath := filepath.Join(piDir, "subagents.json")
			if model != "" {
				out = append(out,
					frontmatterOp(agentPath, "model", model, label),
					jsonSet(modelsPath, []string{string(lens), "model"}, model, label+" [models.json]"),
					jsonSet(profilesPath, []string{"model_profiles", string(lens), "model"}, model, label+" [subagents.json]"),
				)
			}
			thinking := "thinking → " + effort
			out = append(out,
				frontmatterOp(agentPath, "thinking", effort, string(lens)+" "+thinking),
				jsonSet(modelsPath, []string{string(lens), "thinking"}, effort, string(lens)+" "+thinking+" [models.json]"),
				jsonSet(profilesPath, []string{"model_profiles", string(lens), "effort"}, effort, string(lens)+" effort → "+effort+" [subagents.json]"),
			)
		}
	}
	return out
}
