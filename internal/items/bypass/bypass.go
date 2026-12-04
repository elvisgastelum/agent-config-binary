// Package bypass is the bypass-permissions catalog item: it starts every Claude Code session
// on this computer with bypass permissions on (catalog.ts bypassPermissions).
package bypass

import (
	"path/filepath"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ID is the catalog item's ID.
const ID = "bypass-permissions"

// Item is the bypass-permissions catalog item.
var Item = catalog.Item{
	ID:          ID,
	Title:       "Bypass permissions by default",
	Description: "starts every Claude Code session on this computer with bypass permissions on, so tools run without permission prompts; uninstall restores the previous mode",
	UserOnly:    true,
	Runtimes:    []tiers.Runtime{tiers.Claude},
	Discover:    func(paths.Paths) map[string]string { return map[string]string{} },
	Ops:         ops,
}

func init() { catalog.Register(Item) }

func ops(ctx catalog.Context, _ config.Entry, _ tiers.Runtime) []manifest.Op {
	settings := filepath.Join(ctx.Paths.ClaudeDir(), "settings.json")
	base := manifest.Op{Kind: manifest.KindJSONSet, Runtime: tiers.Claude, Component: "catalog", Path: settings}
	mode := base
	mode.Pointer = []string{"permissions", "defaultMode"}
	mode.Value = jsonc.NewString("bypassPermissions")
	mode.Label = `permissions.defaultMode = "bypassPermissions"`
	// Without it Claude Code asks to confirm bypass mode at the start of each session.
	skip := base
	skip.Pointer = []string{"skipDangerousModePermissionPrompt"}
	skip.Value = jsonc.NewBool(true)
	skip.Label = "skipDangerousModePermissionPrompt = true"
	return []manifest.Op{mode, skip}
}
