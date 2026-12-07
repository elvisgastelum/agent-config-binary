package apptest_test

import (
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"

	_ "github.com/elvisgastelum/agent-config/internal/items/continue"
)

// applyContinue does what `agent-config install continue --runtime codex --yes` does, then saves
// a config whose ladder choices differ from the golden.
func applyContinue(minLines int) func(testing.TB, *app.App) {
	return func(t testing.TB, a *app.App) {
		t.Helper()
		cfg := config.Default()
		cfg.Catalog = []config.Entry{{Item: "continue", Runtimes: []tiers.Runtime{"codex"}}}
		plan, err := a.BuildPlan(cfg, []string{catalog.EntryKey("continue", "")})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Apply(cfg, plan); err != nil {
			t.Fatal(err)
		}
		cfg.MinLines = minLines
		if err := a.SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
}

func TestResetMatchesGolden(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: applyContinue(999)})
	h.Press("end", "up", "enter")
	h.WaitFor("Ladder choices reset")
	h.Press("esc")
	h.WaitFor("What do you want to do?")
	h.Press("end", "enter")
	h.Finish()
	h.DiffGolden("continue-user-codex", "01-apply")
}

func TestDiffCatchesUnresetConfig(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: applyContinue(999)})
	h.Press("ctrl+c")
	h.Finish()
	diffs := apptest.Diff(t, h.Env, "continue-user-codex", "01-apply")
	if len(diffs) == 0 || !strings.Contains(strings.Join(diffs, "\n"), "config.json") {
		t.Errorf("want a config.json difference, got %v", diffs)
	}
}
