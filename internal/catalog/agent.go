package catalog

import (
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ModelName is how a runtime names the model of a tier in prose. An empty effort is the fast
// rung's, even when tier is set, as in the TypeScript default parameter; an empty tier is fast.
// Codex, and a tier without a model, name the session model and the effort.
func ModelName(runtime tiers.Runtime, tm tiers.TierMap, effort tiers.Effort, tier tiers.Tier) string {
	if effort == "" {
		effort = tm[tiers.Fast].Effort
	}
	if tier == "" {
		tier = tiers.Fast
	}
	model := tm[tier].Model
	if runtime == tiers.Codex || model == "" {
		if model == "" {
			model = "session model"
		}
		return model + ", " + string(effort) + " effort"
	}
	return model
}

// Agent is a catalog agent on one rung (fast unless Tier says otherwise), and what it may do
// in each runtime.
type Agent struct {
	Name, Description, Body string
	// Tier is the rung whose model and effort it runs on; "" means fast.
	Tier tiers.Tier
	// Effort is the thinking effort; "" means the rung's.
	Effort      tiers.Effort
	ClaudeTools []string
	// OpencodeDeny lists OpenCode permissions, each denied.
	OpencodeDeny []string
	// CodexSandbox is "read-only" or "workspace-write".
	CodexSandbox string
	PiTools      []string
}

func quote(s string) string { return jsonc.Marshal(jsonc.NewString(s)) }

// RenderAgent renders the agent's file for a runtime into dir and returns its path and content.
func RenderAgent(runtime tiers.Runtime, dir string, tm tiers.TierMap, a Agent) (path, content string) {
	tier := a.Tier
	if tier == "" {
		tier = tiers.Fast
	}
	model := tm[tier].Model
	effort := a.Effort
	if effort == "" {
		effort = tm[tier].Effort
	}
	body := jsTrimEnd(a.Body) + "\n\n" + contentTeam() + "\n"
	description := quote(a.Description)
	var lines []string
	switch runtime {
	case tiers.Claude:
		lines = []string{"---", "name: " + a.Name, "description: " + description}
		if model != "" {
			lines = append(lines, "model: "+model)
		}
		lines = append(lines, "tools: "+strings.Join(a.ClaudeTools, ", "), "---", "", body)
		return filepath.Join(dir, a.Name+".md"), strings.Join(lines, "\n")
	case tiers.OpenCode:
		lines = []string{"---", "description: " + description, "mode: subagent"}
		if model != "" {
			lines = append(lines, "model: "+model)
		}
		lines = append(lines, "permission:")
		for _, p := range a.OpencodeDeny {
			lines = append(lines, "  "+p+": deny")
		}
		lines = append(lines, "---", "", body)
		return filepath.Join(dir, a.Name+".md"), strings.Join(lines, "\n")
	case tiers.Codex:
		lines = []string{"name = " + quote(a.Name), "description = " + description}
		if model != "" {
			lines = append(lines, "model = "+quote(model))
		}
		lines = append(lines,
			"model_reasoning_effort = "+quote(string(effort)),
			"sandbox_mode = "+quote(a.CodexSandbox),
			"developer_instructions = "+tomlMultiline(body),
			"",
		)
		return filepath.Join(dir, a.Name+".toml"), strings.Join(lines, "\n")
	case tiers.Pi:
		lines = []string{"---", "name: " + a.Name, "description: " + description}
		if model != "" {
			lines = append(lines, "model: "+model)
		}
		lines = append(lines, "thinking: "+string(effort), "tools:")
		for _, t := range a.PiTools {
			lines = append(lines, "  - "+t)
		}
		lines = append(lines, "---", "", body)
		return filepath.Join(dir, a.Name+".md"), strings.Join(lines, "\n")
	}
	return "", ""
}

// contentTeam is the team section every catalog agent ends with.
func contentTeam() string { return content.TeamSection() }

// TomlMultiline is a TOML multi-line basic string for text: it escapes backslashes, quote runs
// and control characters (src/runtimes.ts tomlMultiline), as the agent files of the model
// ladder need.
func TomlMultiline(text string) string { return tomlMultiline(text) }

// tomlMultiline is a TOML multi-line basic string: it escapes backslashes, quote runs and
// control characters (src/runtimes.ts tomlMultiline).
func tomlMultiline(text string) string {
	text = strings.ReplaceAll(text, `\`, `\\`)
	text = strings.ReplaceAll(text, `"""`, `""\"`)
	text = strings.ReplaceAll(text, "\r", `\r`)
	var b strings.Builder
	const hex = "0123456789abcdef"
	for i := 0; i < len(text); i++ {
		c := text[i]
		if c <= 0x08 || c == 0x0b || c == 0x0c || (c >= 0x0e && c <= 0x1f) || c == 0x7f {
			b.WriteString(`\u00`)
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
			continue
		}
		b.WriteByte(c)
	}
	return "\"\"\"\n" + b.String() + "\"\"\""
}
