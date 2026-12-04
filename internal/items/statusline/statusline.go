// Package statusline is the statusline catalog item: the compact Claude Code status line
// (catalog.ts statusline).
//
// Unlike the 0.26 TypeScript item it writes no statusline.sh. The status line runs
// `"<shim>" statusline` through the fixed agi shim (hookcmd.StatusLineValue), so the item
// plans only the settings.json entry. hookcmd.ReconcilePlan, called by app.BuildPlan, inserts
// the shim file op before it, and hookcmd.PruneShim removes the shim on uninstall once no hook
// or status line needs it.
package statusline

import (
	"path/filepath"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ID is the catalog item's ID.
const ID = "statusline"

// Item is the statusline catalog item.
var Item = catalog.Item{
	ID:          ID,
	Title:       "Status line",
	Description: "compact Claude Code status line: directory, git branch and dirty mark, model, context and rate-limit usage",
	UserOnly:    true,
	Runtimes:    []tiers.Runtime{tiers.Claude},
	Discover:    func(paths.Paths) map[string]string { return map[string]string{} },
	Ops:         ops,
}

func init() { catalog.Register(Item) }

func ops(ctx catalog.Context, _ config.Entry, _ tiers.Runtime) []manifest.Op {
	return []manifest.Op{{
		Kind:      manifest.KindJSONSet,
		Runtime:   tiers.Claude,
		Component: "catalog",
		Path:      filepath.Join(ctx.Paths.ClaudeDir(), "settings.json"),
		Pointer:   hookcmd.StatusLinePointer,
		Value:     hookcmd.StatusLineValue(ctx.Paths),
		Label:     "statusLine command",
	}}
}
