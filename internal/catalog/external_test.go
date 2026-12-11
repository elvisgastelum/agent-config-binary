package catalog_test

import (
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// These items register from outside the package, so the test proves that an item and a
// composer can be added using only the exported API.
func init() {
	catalog.Register(catalog.Item{
		ID:          "fake-item",
		Title:       "Fake item",
		Description: "a fake",
		Ops: func(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
			return []manifest.Op{{
				Kind:      manifest.KindFile,
				Runtime:   runtime,
				Component: "catalog",
				Path:      catalog.LayoutFor(ctx.Paths, runtime, entry.Project).Skills + "/fake/SKILL.md",
				Label:     "fake skill",
				Content:   catalog.Compose(ctx, "fake-item", entry.Project, runtime, "fake body\n"),
			}}
		},
	})
	catalog.Register(catalog.Item{
		ID:       "fake-user-only",
		UserOnly: true,
		Ops: func(catalog.Context, config.Entry, tiers.Runtime) []manifest.Op {
			return nil
		},
	})
	catalog.RegisterComposer(catalog.Composer{
		Item:    "fake-composer",
		Targets: []string{"fake-item"},
		Section: func(catalog.Context, config.Entry, string, tiers.Runtime) (string, bool) {
			return "composed", true
		},
	})
	catalog.Register(catalog.Item{
		ID: "fake-composer",
		Ops: func(catalog.Context, config.Entry, tiers.Runtime) []manifest.Op {
			return nil
		},
	})
}

func externalPaths() paths.Paths {
	return paths.New(map[string]string{"HOME": "/h"}, paths.Posix(), func() string { return "/h" })
}

func TestExternalRegistration(t *testing.T) {
	if _, ok := catalog.Lookup("fake-item"); !ok {
		t.Fatal("fake-item not registered")
	}
	if !catalog.IsComposer("fake-composer") {
		t.Fatal("fake-composer is not a composer")
	}
	var ids []string
	for _, it := range catalog.Items() {
		ids = append(ids, it.ID)
	}
	if !slices.Contains(ids, "fake-item") || !slices.Contains(ids, "fake-user-only") {
		t.Errorf("Items() = %v", ids)
	}
}

func TestExternalOpsComposed(t *testing.T) {
	ctx := catalog.Context{
		Config: config.Config{Catalog: []config.Entry{
			{Item: "fake-item", Runtimes: []tiers.Runtime{tiers.Claude}},
			{Item: "fake-composer", Runtimes: []tiers.Runtime{tiers.Claude}},
		}},
		Paths: externalPaths(),
	}
	ops := catalog.Ops(ctx, nil)
	if len(ops) != 1 {
		t.Fatalf("got %d ops, want 1: %+v", len(ops), ops)
	}
	if ops[0].Item != "fake-item@user" || ops[0].Path != filepath.FromSlash("/h/.claude/skills")+"/fake/SKILL.md" {
		t.Errorf("op = %+v", ops[0])
	}
	if ops[0].Content != "fake body\n\ncomposed\n" {
		t.Errorf("Content = %q", ops[0].Content)
	}

	ctx.Config.Catalog = ctx.Config.Catalog[:1]
	ops = catalog.Ops(ctx, nil)
	if len(ops) != 1 || ops[0].Content != "fake body\n" {
		t.Errorf("without composer: %+v", ops)
	}

	cfg := config.Config{Catalog: []config.Entry{
		{Item: "fake-item", Runtimes: []tiers.Runtime{tiers.Claude}},
		{Item: "fake-composer", Runtimes: []tiers.Runtime{tiers.Claude}},
	}}
	if got := catalog.WithComposed(cfg, []string{"fake-composer@user"}); !reflect.DeepEqual(got, []string{"fake-composer@user", "fake-item@user"}) {
		t.Errorf("WithComposed = %v", got)
	}
}

func TestExternalConfigNormalisation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("config.Parse drops the project entry \"/repo\" on Windows because a rooted path without a drive letter is not absolute there; the fixture has no Windows-absolute form (RIG-113)")
	}
	const in = `{"version":1,"catalog":[` +
		`{"item":"unknown-item","runtimes":["claude"],"settings":{}},` +
		`{"item":"fake-user-only","project":"/repo","runtimes":["claude"],"settings":{}},` +
		`{"item":"fake-user-only","runtimes":["claude"],"settings":{}},` +
		`{"item":"fake-item","project":"/repo","runtimes":["claude"],"settings":{}}]}`
	cfg, err := config.Parse([]byte(in), catalog.ConfigOptions())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, e := range cfg.Catalog {
		keys = append(keys, catalog.EntryKey(e.Item, e.Project))
	}
	if want := []string{"fake-user-only@user", "fake-item@/repo"}; !slices.Equal(keys, want) {
		t.Errorf("catalog keys = %v, want %v", keys, want)
	}
	if got := catalog.ConfigOptions().Renames["kick-off"]; got != "brief" {
		t.Errorf("Renames[kick-off] = %q", got)
	}
}
