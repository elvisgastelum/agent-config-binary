package t3_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/items/t3"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type scenario struct {
	Name     string
	Item     string
	Scope    string
	Runtimes []tiers.Runtime
	Settings []string
}

func loadScenario(t *testing.T, name string) scenario {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenBase, name, "scenario.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s scenario
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGoldenBase(t *testing.T) {
	for _, rt := range []string{"claude", "codex", "opencode", "pi"} {
		for _, scope := range []string{"user", "project"} {
			name := t3.ID + "-" + scope + "-" + rt
			t.Run(name, func(t *testing.T) { checkScenario(t, name) })
		}
	}
}

// checkScenario replays 01-apply, 02-reapply and 08-uninstall. The t3 item writes no hook, so
// no deviation of the Go hook form applies and every entry of the recorded tree is compared.
func checkScenario(t *testing.T, name string) {
	s := loadScenario(t, name)
	if len(s.Settings) != 0 {
		t.Fatalf("%s: settings %v are not supported by this test", name, s.Settings)
	}
	e := newEnv(t)
	entry := config.Entry{Item: s.Item, Runtimes: s.Runtimes}
	if s.Scope == "project" {
		entry.Project = e.proj
	}
	cfg := cfgWith(entry)
	key := catalog.EntryKey(entry.Item, entry.Project)
	check := func(step string) {
		want := parseTree(t, filepath.Join(goldenBase, name, step, "tree.txt"))
		compareTree(t, e, goldenBase, name, step, want, e.goTree(t), nil)
	}

	install(t, e, cfg, []string{key})
	check("01-apply")

	plan, err := e.a.BuildPlan(cfg, []string{key})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range plan.Ops {
		if o.Action != ops.ActionUnchanged && o.Action != ops.ActionSkip {
			t.Errorf("re-apply plans %s %s (%s)", o.Action, o.Op.Path, o.Reason)
		}
	}
	install(t, e, cfg, []string{key})
	check("02-reapply")

	out, err := e.a.UninstallSelection(app.Selection{Key: key}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RestoreErrors) != 0 || len(out.Kept()) != 0 {
		t.Errorf("uninstall: %+v", out)
	}
	check("08-uninstall")
}
