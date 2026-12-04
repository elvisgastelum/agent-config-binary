package catalog

import (
	"path/filepath"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Layout is where a runtime reads skills, agents and instructions.
type Layout struct {
	Skills, Agents, Instructions string
}

// LayoutFor is where a runtime reads skills, agents and instructions at user scope (project
// "") or in a project directory.
func LayoutFor(p paths.Paths, runtime tiers.Runtime, project string) Layout {
	if project == "" {
		root := p.RuntimeDir(runtime)
		memory := "AGENTS.md"
		if runtime == tiers.Claude {
			memory = "CLAUDE.md"
		}
		return Layout{
			Skills:       filepath.Join(root, "skills"),
			Agents:       filepath.Join(root, "agents"),
			Instructions: filepath.Join(root, memory),
		}
	}
	switch runtime {
	case tiers.Claude:
		return Layout{
			Skills:       filepath.Join(project, ".claude", "skills"),
			Agents:       filepath.Join(project, ".claude", "agents"),
			Instructions: filepath.Join(project, "CLAUDE.md"),
		}
	case tiers.OpenCode:
		return Layout{
			Skills:       filepath.Join(project, ".opencode", "skills"),
			Agents:       filepath.Join(project, ".opencode", "agents"),
			Instructions: filepath.Join(project, "AGENTS.md"),
		}
	case tiers.Codex:
		return Layout{
			Skills:       filepath.Join(project, ".agents", "skills"),
			Agents:       filepath.Join(project, ".codex", "agents"),
			Instructions: filepath.Join(project, "AGENTS.md"),
		}
	case tiers.Pi:
		return Layout{
			Skills:       filepath.Join(project, ".pi", "skills"),
			Agents:       filepath.Join(project, ".pi", "agents"),
			Instructions: filepath.Join(project, "AGENTS.md"),
		}
	}
	return Layout{}
}

// BlockMarkers are the BEGIN and END markers of an item's managed block, in Markdown
// comments or, with hash, in TOML-style comments.
func BlockMarkers(id string, hash bool) [2]string {
	const note = "managed by agent-config, edits inside this block are overwritten"
	if hash {
		return [2]string{"# BEGIN agent-config:" + id + ": " + note, "# END agent-config:" + id}
	}
	return [2]string{"<!-- BEGIN agent-config:" + id + ": " + note + " -->", "<!-- END agent-config:" + id + " -->"}
}
