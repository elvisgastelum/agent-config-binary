package app

import (
	"errors"
	"os"
	"slices"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Plan is what applying the configuration would do.
type Plan struct {
	Ops []ops.Planned
	// Warnings are lines to show with the plan: the skipped project entries of a full plan.
	// A partial plan has none, as the TypeScript CLI prints them only before a bare install.
	Warnings []string
}

// Changes is the planned ops that create, update or remove something.
func (p Plan) Changes() []ops.Planned {
	var out []ops.Planned
	for _, o := range p.Ops {
		switch o.Action {
		case ops.ActionCreate, ops.ActionUpdate, ops.ActionRemove:
			out = append(out, o)
		}
	}
	return out
}

// BuildPlan plans every saved catalog entry, or with only just those (keys such as
// "kaneo@user"), leaving the other entries alone. Planning a composer also plans the items
// it composes into. Installed parts the configuration no longer produces plan as removals.
func (a *App) BuildPlan(cfg config.Config, only []string) (Plan, error) {
	if only != nil {
		only = catalog.WithComposed(cfg, only)
	}
	m, err := manifest.Load(a.Paths().StatePaths().Manifest)
	if err != nil {
		return Plan{}, err
	}
	records := map[string]*manifest.Record{}
	for _, r := range m.Records {
		records[manifest.RecordKey(r)] = r
	}
	opsList := catalog.Ops(a.Context(cfg), only)
	wanted := map[string]bool{}
	for _, op := range opsList {
		wanted[manifest.OpKey(op)] = true
	}
	// Entries whose project directory is gone are neither applied nor cleaned up from here.
	missingEntries := catalog.MissingProjects(cfg)
	missing := map[string]bool{}
	for _, e := range missingEntries {
		missing[catalog.EntryKey(e.Item, e.Project)] = true
	}
	keys := only
	if keys == nil {
		keys = make([]string, 0, len(cfg.Catalog))
		for _, e := range cfg.Catalog {
			keys = append(keys, catalog.EntryKey(e.Item, e.Project))
		}
	}
	planned := map[string]bool{}
	for _, k := range keys {
		if !missing[k] {
			planned[k] = true
		}
	}
	ladder := catalog.LadderRuntimes(cfg)
	// A full re-apply also undoes what an item this version does not have installed; an item a
	// newer agent-config installed is kept; a project whose directory is gone is left alone.
	retired := func(key string, ver *string) bool {
		item, project := catalog.ParseEntryKey(key)
		if _, ok := catalog.Lookup(item); ok {
			return false
		}
		if ver != nil && version.IsNewer(*ver, a.Version()) {
			return false
		}
		if project == "" {
			return true
		}
		_, err := os.Stat(project)
		return err == nil
	}
	var out []ops.Planned
	for _, r := range m.Records {
		if r.Item == nil {
			continue
		}
		item := *r.Item
		// The hook shim is not a catalog entry: ReconcilePlan owns its whole lifecycle,
		// including a shim at an old path that a remaining hook still runs.
		if item == hookcmd.ShimItem {
			continue
		}
		if (!planned[item] && (only != nil || !retired(item, r.Version))) || wanted[manifest.RecordKey(r)] {
			continue
		}
		if item == manifest.LadderItem &&
			(!slices.Contains(ladder, r.Runtime) || !slices.Contains(cfg.Components, r.Component)) {
			continue
		}
		out = append(out, ops.PlanRemoval(r))
	}
	for _, op := range opsList {
		p, err := a.Engine.PlanOp(op, records[manifest.OpKey(op)])
		if err != nil {
			return Plan{}, err
		}
		out = append(out, p)
	}
	out, err = hookcmd.ReconcilePlan(a.Engine, out, m.Records)
	// On Windows the shim is a launcher .exe shipped in the release zip, never written by an
	// op, so ReconcilePlan reports ErrWindowsShim alongside the plan to keep.
	if err != nil && !errors.Is(err, hookcmd.ErrWindowsShim) {
		return Plan{}, err
	}
	return Plan{Ops: out, Warnings: a.warnings(cfg, only)}, nil
}

// warnings is the missing-project lines, for a full plan only.
func (a *App) warnings(cfg config.Config, only []string) []string {
	if only != nil {
		return nil
	}
	return catalog.MissingProjectWarnings(cfg)
}
