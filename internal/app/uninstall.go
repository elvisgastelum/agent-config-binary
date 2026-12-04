package app

import (
	"slices"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// RestoreShared puts back catalog files the remaining runtimes still use after some runtimes
// were uninstalled: a project's AGENTS.md block is shared by OpenCode, Codex and Pi but
// recorded under one of them. removed is the paths the uninstall removed.
func (a *App) RestoreShared(cfg config.Config, removed []string) ([]ops.OpError, error) {
	keys := make([]string, 0, len(cfg.Catalog))
	for _, e := range cfg.Catalog {
		keys = append(keys, catalog.EntryKey(e.Item, e.Project))
	}
	plan, err := a.BuildPlan(cfg, keys)
	if err != nil {
		return nil, err
	}
	// A block stripped from a file that stays (a project's own AGENTS.md) plans as an update.
	var back []ops.Planned
	for _, p := range plan.Ops {
		if (p.Action == ops.ActionCreate || p.Action == ops.ActionUpdate) && slices.Contains(removed, p.Op.Path) {
			back = append(back, p)
		}
	}
	res, err := a.Engine.ApplyPlan(back)
	if err != nil {
		return nil, err
	}
	return res.Errors, nil
}

// Selection limits an uninstall to one catalog entry and/or some runtimes.
type Selection struct {
	// Key is the entry key such as "kaneo@user"; "" means every entry.
	Key string
	// Runtimes limits the uninstall to these runtimes; empty means all.
	Runtimes []tiers.Runtime
}

// UninstallOutcome is what UninstallSelection did.
type UninstallOutcome struct {
	Results []ops.UndoResult
	// RestoreErrors are shared files the remaining runtimes need that could not be put back.
	RestoreErrors []ops.OpError
}

// Kept is the results whose files were kept because the user changed them.
func (o UninstallOutcome) Kept() []ops.UndoResult {
	var out []ops.UndoResult
	for _, r := range o.Results {
		if r.Outcome == ops.UndoKeptModified {
			out = append(out, r)
		}
	}
	return out
}

// UninstallSelection undoes what agent-config installed, limited to sel, then updates the saved
// configuration so install does not bring it back. An entry whose files were kept because the
// user changed them stays saved, so a later forced run can remove them.
func (a *App) UninstallSelection(sel Selection, force bool) (UninstallOutcome, error) {
	results, err := a.Engine.Uninstall(func(r *manifest.Record) bool {
		return (sel.Key == "" || (r.Item != nil && *r.Item == sel.Key)) &&
			(len(sel.Runtimes) == 0 || slices.Contains(sel.Runtimes, r.Runtime))
	}, force)
	if err != nil {
		return UninstallOutcome{}, err
	}
	// The shim goes once no remaining hook needs it.
	pruned, err := hookcmd.PruneShim(a.Engine, force)
	if err != nil {
		return UninstallOutcome{Results: results}, err
	}
	results = append(results, pruned...)
	kept := map[string]bool{}
	for _, r := range results {
		if r.Outcome == ops.UndoKeptModified && r.Record.Item != nil {
			kept[*r.Record.Item] = true
		}
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		return UninstallOutcome{Results: results}, err
	}
	// The ladder forgets its runtimes even when it kept edited files: its kept files stay in the
	// manifest for a forced run, and RestoreShared must not put the removed ones back.
	catalog.ForgetCatalog(&cfg, func(e config.Entry) bool {
		key := catalog.EntryKey(e.Item, e.Project)
		return (sel.Key == "" || key == sel.Key) && (e.Item == config.LadderItem || !kept[key])
	}, sel.Runtimes)
	if err := a.SaveConfig(cfg); err != nil {
		return UninstallOutcome{Results: results}, err
	}
	out := UninstallOutcome{Results: results}
	// Only a partial uninstall can leave other runtimes needing a file it removed.
	if len(sel.Runtimes) > 0 {
		var removed []string
		for _, r := range results {
			if r.Outcome != ops.UndoKeptModified {
				removed = append(removed, r.Record.Path)
			}
		}
		errs, err := a.RestoreShared(cfg, removed)
		if err != nil {
			return out, err
		}
		out.RestoreErrors = errs
	}
	// Without the T3 or Figma item (or one of its runtimes), the actions at its scope drop its lines.
	if sel.Key != "" {
		item, _ := catalog.ParseEntryKey(sel.Key)
		if catalog.IsComposer(item) {
			var composed []string
			for _, k := range catalog.WithComposed(cfg, []string{sel.Key}) {
				if k != sel.Key {
					composed = append(composed, k)
				}
			}
			if len(composed) > 0 {
				plan, err := a.BuildPlan(cfg, composed)
				if err != nil {
					return out, err
				}
				res, err := a.Engine.ApplyPlan(plan.Ops)
				if err != nil {
					return out, err
				}
				out.RestoreErrors = append(out.RestoreErrors, res.Errors...)
			}
		}
	}
	return out, nil
}
