package catalog

import (
	"fmt"
	"os"
	"slices"

	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// order is the 0.26 CATALOG order: Items lists these first, in this order, and any other
// registered item after them in registration order.
var order = []string{"model-ladder", "kaneo", "commit", "continue", "brief", "planning", "t3-code-integration", "figma-source-of-truth", "statusline", "bypass-permissions", "fix-claude-code-permissions"}

var (
	registered []Item
	byID       = map[string]Item{}
)

// Register adds an item to the catalog. It is meant to be called from an item package's
// init, and panics on an empty ID, a nil Ops or a duplicate ID.
func Register(item Item) {
	if item.ID == "" {
		panic("catalog: item with empty ID")
	}
	if item.Ops == nil {
		panic("catalog: item " + item.ID + " has no Ops")
	}
	if _, dup := byID[item.ID]; dup {
		panic("catalog: duplicate item " + item.ID)
	}
	registered = append(registered, item)
	byID[item.ID] = item
}

// Items returns the registered items in catalog order. The slice is a copy.
func Items() []Item {
	out := make([]Item, 0, len(registered))
	for _, id := range order {
		if it, ok := byID[id]; ok {
			out = append(out, it)
		}
	}
	for _, it := range registered {
		if !slices.Contains(order, it.ID) {
			out = append(out, it)
		}
	}
	return out
}

// Lookup returns the registered item with the id.
func Lookup(id string) (Item, bool) {
	it, ok := byID[id]
	return it, ok
}

// ConfigOptions is the catalog knowledge for config.LoadWith and config.Parse, so that
// normalisation drops unknown items and the project entries of userOnly items, and applies
// the renames, all from the registry.
func ConfigOptions() config.Options {
	var items []config.Item
	for _, it := range Items() {
		items = append(items, config.Item{ID: it.ID, UserOnly: it.UserOnly})
	}
	return config.Options{Items: items, Renames: config.RenamedItems}
}

// LadderRuntimes is the runtimes the model ladder is installed for; nil when it is not installed.
func LadderRuntimes(cfg config.Config) []tiers.Runtime {
	for _, e := range cfg.Catalog {
		if e.Item == config.LadderItem {
			return e.Runtimes
		}
	}
	return nil
}

// MissingProjects is the project entries whose repository directory no longer exists; they
// are skipped, not recreated.
func MissingProjects(cfg config.Config) []config.Entry {
	var out []config.Entry
	for _, e := range cfg.Catalog {
		if e.Project == "" {
			continue
		}
		if _, err := os.Stat(e.Project); err != nil {
			out = append(out, e)
		}
	}
	return out
}

// MissingProjectWarnings is one line per skipped project entry, telling how to forget it.
func MissingProjectWarnings(cfg config.Config) []string {
	var out []string
	for _, e := range MissingProjects(cfg) {
		out = append(out, fmt.Sprintf("%s: project directory %s is gone; skipped. Run `agent-config uninstall %s --project %s` to forget it.", e.Item, e.Project, e.Item, e.Project))
	}
	return out
}

// Ops is the ops for the saved catalog entries: only those whose key is in keys when keys is
// non-nil (an empty non-nil keys plans nothing). At project scope several runtimes share
// AGENTS.md; that block is planned once, for the first runtime. The ladder is planned first.
// Ops are tagged with their entry key and returned in first-seen order.
func Ops(ctx Context, keys []string) []manifest.Op {
	missing := map[string]bool{}
	for _, e := range MissingProjects(ctx.Config) {
		missing[EntryKey(e.Item, e.Project)] = true
	}
	var entries []config.Entry
	for _, e := range ctx.Config.Catalog {
		if e.Item == config.LadderItem {
			entries = append(entries, e)
		}
	}
	for _, e := range ctx.Config.Catalog {
		if e.Item != config.LadderItem {
			entries = append(entries, e)
		}
	}
	var out []manifest.Op
	seen := map[string]bool{}
	for _, entry := range entries {
		key := EntryKey(entry.Item, entry.Project)
		item, ok := Lookup(entry.Item)
		if !ok || (keys != nil && !slices.Contains(keys, key)) || missing[key] {
			continue
		}
		for _, runtime := range entry.Runtimes {
			for _, op := range item.Ops(ctx, entry, runtime) {
				op.Item = key
				k := manifest.OpKey(op)
				if !seen[k] {
					seen[k] = true
					out = append(out, op)
				}
			}
		}
	}
	return out
}

// SettingDefault is a setting's default and where it came from.
type SettingDefault struct {
	Value string
	// Source is "saved" or "discovered".
	Source string
}

// EntryDefaults are the defaults for installing an item at a scope.
type EntryDefaults struct {
	// Saved is the entry already saved at the scope, if any.
	Saved    *config.Entry
	Runtimes []tiers.Runtime
	Settings map[string]SettingDefault
}

// DefaultsFor is the defaults for installing an item at a scope, shared by the CLI and the
// TUI: runtimes come from the saved entry, else the ladder's runtimes, else detected();
// settings from the saved entry, else what this machine already has configured.
func DefaultsFor(item Item, project string, ctx Context, detected func() []tiers.Runtime) EntryDefaults {
	want := EntryKey(item.ID, project)
	var saved *config.Entry
	for i := range ctx.Config.Catalog {
		e := ctx.Config.Catalog[i]
		if EntryKey(e.Item, e.Project) == want {
			saved = &e
			break
		}
	}
	runtimes := []tiers.Runtime{}
	if len(item.Runtimes) == 1 {
		runtimes = append(runtimes, item.Runtimes...)
	} else {
		var base []tiers.Runtime
		if saved != nil && len(saved.Runtimes) > 0 {
			base = saved.Runtimes
		} else if ladder := LadderRuntimes(ctx.Config); len(ladder) > 0 {
			base = ladder
		} else {
			base = detected()
		}
		for _, r := range base {
			if item.Supports(r) {
				runtimes = append(runtimes, r)
			}
		}
	}
	var discovered map[string]string
	if item.Discover != nil {
		discovered = item.Discover(ctx.Paths)
	}
	settings := map[string]SettingDefault{}
	for _, s := range item.Settings {
		var own string
		if saved != nil {
			own, _ = saved.Settings.Get(s.Key)
		}
		if own != "" {
			settings[s.Key] = SettingDefault{Value: own, Source: "saved"}
		} else if discovered[s.Key] != "" {
			settings[s.Key] = SettingDefault{Value: discovered[s.Key], Source: "discovered"}
		}
	}
	return EntryDefaults{Saved: saved, Runtimes: runtimes, Settings: settings}
}

// UpsertEntry adds the entry, replacing any with the same item and scope.
func UpsertEntry(cfg *config.Config, e config.Entry) {
	key := EntryKey(e.Item, e.Project)
	out := make([]config.Entry, 0, len(cfg.Catalog)+1)
	for _, x := range cfg.Catalog {
		if EntryKey(x.Item, x.Project) != key {
			out = append(out, x)
		}
	}
	cfg.Catalog = append(out, e)
}

// ForgetCatalog drops uninstalled runtimes from the entries match selects, and drops entries
// left with none. An empty runtimes drops every matching entry.
func ForgetCatalog(cfg *config.Config, match func(config.Entry) bool, runtimes []tiers.Runtime) {
	out := make([]config.Entry, 0, len(cfg.Catalog))
	for _, e := range cfg.Catalog {
		if !match(e) {
			out = append(out, e)
			continue
		}
		var left []tiers.Runtime
		if len(runtimes) > 0 {
			for _, r := range e.Runtimes {
				if !slices.Contains(runtimes, r) {
					left = append(left, r)
				}
			}
		}
		if len(left) > 0 {
			e.Runtimes = left
			out = append(out, e)
		}
	}
	cfg.Catalog = out
}
