// Package macfixskill is the fix-claude-code-permissions catalog item: its ID, title and the
// skill that tells an agent how to run `agent-config fix-claude-code` without ever seeing the
// admin password (macfix-skill.ts, catalog.ts fixClaudeCodePermissions). The skill renders from
// content/macfixskill.
package macfixskill

import (
	"path/filepath"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ID is the catalog item's ID, and Skill the name of the skill it installs (MACFIX_ITEM,
// MACFIX_SKILL).
const (
	ID    = "fix-claude-code-permissions"
	Skill = ID
)

// Title is the item's title (MACFIX_TITLE).
const Title = "Fix Claude Code Permissions (MacOS)"

// FixCommand is the agent-config subcommand the skill runs (macfix.ts FIX_COMMAND).
const FixCommand = "fix-claude-code"

type skillData struct {
	Skill, Title, Cmd, T3SectionHeading, T3Gate, T3Server string
}

// SkillMarkdown returns the skill: diagnose first, repair only on request, and keep the admin
// password out of the chat (macfixSkillMarkdown).
func SkillMarkdown() string {
	return content.MustRender("macfixskill/skill.md.tmpl", skillData{
		Skill: Skill, Title: Title, Cmd: "agent-config " + FixCommand,
		T3SectionHeading: content.T3SectionHeading, T3Gate: content.T3Gate, T3Server: content.T3Server,
	})
}

// Item is the fix-claude-code-permissions catalog item.
var Item = catalog.Item{
	ID:          ID,
	Title:       Title,
	Description: "skill that unblocks a Claude Code binary macOS refuses to launch, on this Mac or another over ssh, with `agent-config fix-claude-code`; the admin password is typed hidden in the TUI or comes from a password file, and inside T3 Code through `request_secret`, never in chat",
	UserOnly:    true,
	Discover:    func(paths.Paths) map[string]string { return map[string]string{} },
	Ops: func(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
		return []manifest.Op{{
			Kind:      manifest.KindFile,
			Runtime:   runtime,
			Component: "catalog",
			Path:      filepath.Join(catalog.LayoutFor(ctx.Paths, runtime, entry.Project).Skills, Skill, "SKILL.md"),
			Content:   SkillMarkdown(),
			Label:     "fix claude code permissions skill " + Skill,
		}}
	},
}

func init() { catalog.Register(Item) }

// Outputs lists every text the item renders from content/macfixskill.
func Outputs() []content.Output {
	return []content.Output{{Kind: content.KindSkill, Name: Skill, Template: "macfixskill/skill.md.tmpl"}}
}
