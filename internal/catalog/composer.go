package catalog

import (
	"slices"

	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Composer is an item that adds lines to other items' text, such as the T3 Code item adding
// its lines to the actions.
type Composer struct {
	// Item is the composing item, such as t3-code-integration.
	Item string
	// Targets are the items it adds lines to.
	Targets []string
	// Section gets the composer's own entry at the target's scope and returns the lines for
	// that target and runtime; ok false adds nothing (for example Figma with no track on).
	Section func(ctx Context, entry config.Entry, target string, runtime tiers.Runtime) (string, bool)
}

// composerOrder is the order sections are appended in: Figma first, then T3. Composers not
// listed come after, in registration order.
var composerOrder = []string{"figma-source-of-truth", "t3-code-integration"}

var composers []Composer

// RegisterComposer adds a composer. It panics on an empty Item, a nil Section or a duplicate Item.
func RegisterComposer(c Composer) {
	if c.Item == "" {
		panic("catalog: composer with empty Item")
	}
	if c.Section == nil {
		panic("catalog: composer " + c.Item + " has no Section")
	}
	if IsComposer(c.Item) {
		panic("catalog: duplicate composer " + c.Item)
	}
	composers = append(composers, c)
}

// IsComposer reports whether planning or removing this item re-renders other items at its scope.
func IsComposer(item string) bool {
	return slices.ContainsFunc(composers, func(c Composer) bool { return c.Item == item })
}

func orderedComposers() []Composer {
	var out []Composer
	for _, id := range composerOrder {
		for _, c := range composers {
			if c.Item == id {
				out = append(out, c)
			}
		}
	}
	for _, c := range composers {
		if !slices.Contains(composerOrder, c.Item) {
			out = append(out, c)
		}
	}
	return out
}

// WithComposed is the keys to plan with the composed items added: planning a composer at a
// scope also re-renders that scope's items that carry its lines, so they follow it. Without
// a composer key the keys come back unchanged; otherwise duplicates are dropped.
func WithComposed(cfg config.Config, keys []string) []string {
	type target struct {
		items   []string
		project string
	}
	var targets []target
	for _, k := range keys {
		item, project := ParseEntryKey(k)
		for _, c := range composers {
			if c.Item == item {
				targets = append(targets, target{c.Targets, project})
				break
			}
		}
	}
	if len(targets) == 0 {
		return keys
	}
	out := slices.Clone(keys)
	seen := map[string]bool{}
	deduped := out[:0]
	add := func(k string) {
		if !seen[k] {
			seen[k] = true
			deduped = append(deduped, k)
		}
	}
	for _, k := range keys {
		add(k)
	}
	for _, e := range cfg.Catalog {
		for _, t := range targets {
			if slices.Contains(t.items, e.Item) && t.project == e.Project {
				add(EntryKey(e.Item, e.Project))
				break
			}
		}
	}
	return deduped
}

// Compose is the target item's text with each applicable composer's section appended. A
// composer applies when its entry is saved at the same project scope for that runtime; a
// user-scope composer does not reach a project's items, which are committed and read on
// machines without it.
func Compose(ctx Context, target, project string, runtime tiers.Runtime, text string) string {
	for _, c := range orderedComposers() {
		if !slices.Contains(c.Targets, target) {
			continue
		}
		for _, e := range ctx.Config.Catalog {
			if e.Item == c.Item && e.Project == project && slices.Contains(e.Runtimes, runtime) {
				if section, ok := c.Section(ctx, e, target, runtime); ok {
					text = jsTrimEnd(text) + "\n\n" + section + "\n"
				}
				break
			}
		}
	}
	return text
}
