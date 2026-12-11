package ladder_test

import (
	"bufio"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
	"github.com/elvisgastelum/agent-config/internal/tui/ladder"

	_ "github.com/elvisgastelum/agent-config/internal/items/all"
)

// clear empties a text question (ctrl+u); every other name is an apptest key or typed text.
const clear = "<ctrl+u>"

// openLadder opens Catalog and picks the model ladder, as a user does; "Install or update"
// comes first when the ladder is already saved.
func openLadder(t testing.TB, h *apptest.Harness) {
	t.Helper()
	cfg, err := h.App.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	h.Press("enter")
	h.WaitFor("Which catalog item?")
	h.Press("home")
	for _, it := range catalog.Items() {
		if it.ID == config.LadderItem {
			break
		}
		h.Press("down")
	}
	h.Press("enter")
	if slices.ContainsFunc(cfg.Catalog, func(e config.Entry) bool { return e.Item == config.LadderItem }) {
		h.WaitFor("Install or update")
		h.Press("enter")
	}
}

func press(h *apptest.Harness, keys ...string) {
	for _, k := range keys {
		if k == clear {
			h.TM.Send(tea.KeyMsg{Type: tea.KeyCtrlU})
			continue
		}
		h.Press(k)
	}
}

func rep(k string, n int) []string { return slices.Repeat([]string{k}, n) }

func seq(parts ...[]string) []string { return slices.Concat(parts...) }

// pick selects runtime i (claude, opencode, codex, pi) on the first question of a fresh home,
// where nothing is detected and so nothing is preselected.
func pick(i int) []string { return seq(rep("down", i), []string{" ", "enter"}) }

var (
	keep = []string{"enter"}
	// customModels answers "Customize per runtime" for one runtime with the --model and
	// --effort values of the *-custom scenarios: fast=custom-fast, balanced effort high,
	// deep=custom-deep.
	customModels = []string{"down", "down", "enter",
		clear, "custom-fast", "enter", "enter",
		"enter", "down", "enter",
		clear, "custom-deep", "enter", "enter"}
	// customReviews sets review-risk to deep.
	customReviews = []string{"down", "enter", "down", "enter", "enter", "enter", "enter", "enter"}
	minLines200   = []string{clear, "200", "enter"}
	confirm       = []string{"enter"}
)

// unreachable is what the 0.26 TUI cannot set the way the CLI golden has it.
//
// The TS TUI writes only the parts the chosen runtimes offer (src/tui.ts ladderFlow: "Install
// which parts?" lists them and its answer replaces config.components), while the CLI golden
// keeps all five. The parts a runtime does not offer install nothing for it, so the manifest
// is compared as is.
//
// The TUI asks the review rungs only when review-models is offered, and the read guard only
// with Claude Code; for other runtimes it keeps the saved values. Scenarios that set those
// with the CLI start from a saved config that holds them, as if set by an earlier install.
type unreachable struct {
	// components is what the TUI writes; nil means it matches the golden.
	components []string
	// reviewRisk and minLines are saved before the flow: review-risk=deep, min lines 200.
	reviewRisk, minLines bool
}

var ladderScenarios = []struct {
	name string
	keys []string
	skip unreachable
}{
	{"model-ladder-user-claude", seq(pick(0), keep, keep, keep, keep, confirm), unreachable{}},
	{"model-ladder-user-claude-existing", seq(keep, keep, keep, keep, keep, confirm), unreachable{}},
	{"model-ladder-user-claude-components",
		seq(pick(0), []string{"down", "down", " ", "down", " ", "down", " ", "enter"}, keep, confirm), unreachable{}},
	{"model-ladder-user-claude-custom", seq(pick(0), keep, customModels, customReviews, minLines200, confirm), unreachable{}},
	{"model-ladder-user-all", seq([]string{"a", "enter"}, keep, keep, keep, keep, confirm), unreachable{}},
	{"model-ladder-user-opencode", seq(pick(1), keep, keep, keep, confirm),
		unreachable{components: []string{"agents", "skill", "instructions", "review-models"}}},
	{"model-ladder-user-opencode-components",
		seq(pick(1), []string{"down", "down", " ", "down", " ", "enter"}, keep, confirm), unreachable{}},
	{"model-ladder-user-opencode-custom", seq(pick(1), keep, customModels, customReviews, confirm),
		unreachable{components: []string{"agents", "skill", "instructions", "review-models"}, minLines: true}},
	{"model-ladder-user-codex", seq(pick(2), keep, keep, confirm),
		unreachable{components: []string{"agents", "skill", "instructions"}}},
	{"model-ladder-user-codex-components", seq(pick(2), []string{"down", "down", " ", "enter"}, keep, confirm), unreachable{}},
	{"model-ladder-user-codex-custom", seq(pick(2), keep, customModels, confirm),
		unreachable{components: []string{"agents", "skill", "instructions"}, reviewRisk: true, minLines: true}},
	{"model-ladder-user-pi", seq(pick(3), keep, keep, keep, confirm),
		unreachable{components: []string{"agents", "skill", "instructions", "review-models"}}},
	{"model-ladder-user-pi-components",
		seq(pick(3), []string{"down", "down", " ", "down", " ", "enter"}, keep, confirm), unreachable{}},
	{"model-ladder-user-pi-custom", seq(pick(3), keep, customModels, customReviews, confirm),
		unreachable{components: []string{"agents", "skill", "instructions", "review-models"}, minLines: true}},
}

// TestLadderScenarios drives the ladder flow with each scenario's choices and diffs the config
// and manifest with the scenario's CLI golden.
func TestLadderScenarios(t *testing.T) {
	for _, sc := range ladderScenarios {
		t.Run(sc.name, func(t *testing.T) {
			h := apptest.Start(t, apptest.Options{Setup: func(t testing.TB, a *app.App) {
				seed(sc.name)(t, a)
				preset(t, a, sc.skip)
			}})
			openLadder(t, h)
			h.WaitFor("Configure which agents?")
			if sc.skip.reviewRisk || sc.skip.minLines {
				// The flow holds the preset now; the CLI golden ran in an empty home, so drop
				// the saved config's directory before anything is installed (it is the parent
				// of OpenCode's directory, which the manifest records as created).
				if err := os.RemoveAll(filepath.Join(h.Env.Home, ".config")); err != nil {
					t.Fatal(err)
				}
			}
			press(h, sc.keys...)
			h.WaitFor("Restart running agent sessions")
			press(h, "esc")
			h.WaitFor("What do you want to do?")
			press(h, "end", "enter")
			out := h.AfterQuit()
			if !strings.HasPrefix(out, ladder.Applied+"\n") || !strings.HasSuffix(out, ladder.RestartHint+"\nDone.\n") {
				t.Errorf("after quit = %q", out)
			}
			alignUnreachable(t, h, sc.name, sc.skip)
			if runtime.GOOS == "windows" {
				t.Skip("the Windows manifest.json records native backslash paths (<HOME>\\\\.pi\\\\agent...) in path and createdDirs where the Linux golden has forward slashes; apptest.DiffGolden normalises only the sandbox root prefix and its differences yaml does not list these scenarios, so the manifest cannot be compared")
			}
			h.DiffGolden(sc.name, "01-apply")
		})
	}
}

// TestLadderProjectScope covers model-ladder-project-claude: the CLI refuses --project and
// writes nothing; the TUI never asks for a scope, and backing out writes nothing either.
func TestLadderProjectScope(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openLadder(t, h)
	h.WaitFor("Configure which agents?")
	press(h, " ", "enter")
	h.WaitFor("Install which parts?")
	press(h, "esc", "esc")
	h.WaitFor("What do you want to do?")
	press(h, "end", "enter")
	if out := h.AfterQuit(); out != "Done.\n" {
		t.Errorf("after quit = %q", out)
	}
	h.DiffGolden("model-ladder-project-claude", "01-apply")
}

// TestLadderEscGoesBack checks that Esc undoes the last answer, keeps the earlier ones, and
// leaves the flow from its first question without writing anything.
func TestLadderEscGoesBack(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openLadder(t, h)
	h.WaitFor("Configure which agents?")
	press(h, " ", "enter", "down", "down", " ", "enter", "down", "down", "enter")
	h.WaitFor("fast — fast (first try")
	press(h, clear, "typed", "esc")
	h.WaitFor("Models for each rung")
	// Back on the parts question, the earlier answer (instructions off) is still there.
	press(h, "esc")
	h.WaitFor("◻ Always-on instructions")
	press(h, "esc")
	h.WaitFor("◼ Claude Code")
	press(h, "esc")
	h.WaitFor("What do you want to do?")
	press(h, "end", "enter")
	h.Finish()
	if _, err := os.Stat(filepath.Join(h.Env.Home, ".config", "agent-config", "config.json")); err == nil {
		t.Error("config.json written by a flow left with Esc")
	}
}

// TestLadderAccessible runs the flow in accessible mode: ASCII marks, one line per option.
func TestLadderAccessible(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Accessible: true})
	openLadder(t, h)
	h.WaitFor("> [ ] Claude Code (not found)", "  [ ] OpenCode")
	press(h, " ")
	h.WaitFor("> [x] Claude Code")
	press(h, "enter")
	h.WaitFor("> [x] Ladder agents", "up/down: move | space: toggle")
	press(h, "enter")
	h.WaitFor("> (*) Keep current", "  ( ) Recommended ladder")
	press(h, "enter", "enter")
	h.WaitFor("350_")
	press(h, "enter")
	h.WaitFor("Apply ", "> (*) Yes")
	press(h, "enter")
	h.WaitFor("Restart running agent sessions")
	press(h, "esc", "end", "enter")
	h.Finish()
	h.DiffGolden("model-ladder-user-claude", "01-apply")
}

// TestLadderAnswerOrder checks that answers keep clack's order: the saved runtimes as saved,
// and a part checked again moves to the end, as TS saves the multiselect values unchanged.
func TestLadderAnswerOrder(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: func(t testing.TB, a *app.App) {
		cfg := config.Default()
		cfg.Catalog = []config.Entry{{Item: config.LadderItem, Runtimes: []tiers.Runtime{tiers.Codex, tiers.Claude}}}
		if err := a.SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}})
	openLadder(t, h)
	h.WaitFor("Configure which agents?")
	// Keep codex, claude; uncheck and check agents again; keep models, reviews, min lines.
	press(h, "enter", " ", " ", "enter", "enter", "enter", "enter", "enter")
	h.WaitFor("Restart running agent sessions")
	press(h, "esc", "end", "enter")
	h.Finish()
	cfg, err := h.App.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"skill", "instructions", "read-guard", "review-models", "agents"}; !slices.Equal(cfg.Components, want) {
		t.Errorf("components = %v, want %v", cfg.Components, want)
	}
	if len(cfg.Catalog) != 1 || !slices.Equal(cfg.Catalog[0].Runtimes, []tiers.Runtime{tiers.Codex, tiers.Claude}) {
		t.Errorf("catalog = %+v, want the ladder for codex, claude", cfg.Catalog)
	}
}

// TestLadderUpToDate re-runs the flow over an applied ladder: nothing to change, no question.
func TestLadderUpToDate(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openLadder(t, h)
	h.WaitFor("Configure which agents?")
	press(h, seq(pick(0), keep, keep, keep, keep, confirm)...)
	h.WaitFor("Restart running agent sessions")
	press(h, "esc")
	h.WaitFor("What do you want to do?")
	openLadder(t, h)
	h.WaitFor("◼ Claude Code")
	press(h, "enter", "enter", "enter", "enter", "enter")
	h.WaitFor(ladder.UpToDate)
	press(h, "esc", "end", "enter")
	if out := h.AfterQuit(); !strings.HasSuffix(out, ladder.UpToDate+"\nDone.\n") {
		t.Errorf("after quit = %q", out)
	}
	h.DiffGolden("model-ladder-user-claude", "02-reapply")
}

// TestResetLadderChoices installs the custom ladder, then resets: the config is the default
// ladder with the catalog kept, and the installed files are left as they are.
func TestResetLadderChoices(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openLadder(t, h)
	h.WaitFor("Configure which agents?")
	press(h, seq(pick(0), keep, customModels, customReviews, minLines200, confirm)...)
	h.WaitFor("Restart running agent sessions")
	manifest := filepath.Join(h.Env.Home, ".local", "state", "agent-config", "manifest.json")
	installed, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	press(h, "esc", "end", "up", "enter")
	h.WaitFor(tuiapp.ResetMessage)
	press(h, "esc", "end", "enter")
	if out := h.AfterQuit(); !strings.HasSuffix(out, tuiapp.ResetMessage+"\nDone.\n") {
		t.Errorf("after quit = %q", out)
	}
	// The config is the default ladder with the catalog kept, as the plain install saves it.
	if diffs := apptest.Diff(t, h.Env, "model-ladder-user-claude", "01-apply"); len(diffs) != 0 {
		t.Errorf("config after reset: %v", diffs)
	}
	// Nothing installed changed: the manifest still holds the custom ladder.
	if after, err := os.ReadFile(manifest); err != nil || string(after) != string(installed) {
		t.Errorf("manifest changed by the reset (%v)", err)
	}
	// The custom choices are gone from the config and only from it.
	diffs := apptest.Diff(t, h.Env, "model-ladder-user-claude-custom", "01-apply")
	if len(diffs) != 1 || !strings.HasPrefix(diffs[0], "model-ladder-user-claude-custom/01-apply/config.json") {
		t.Errorf("want only a config.json difference from the custom golden, got %v", diffs)
	}
}

// preset saves the CLI-only settings of u as an earlier install would have left them.
func preset(t testing.TB, a *app.App, u unreachable) {
	t.Helper()
	if !u.reviewRisk && !u.minLines {
		return
	}
	cfg := config.Default()
	if u.reviewRisk {
		cfg.ReviewTiers[tiers.LensRisk] = tiers.Deep
	}
	if u.minLines {
		cfg.MinLines = 200
	}
	if err := a.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
}

// alignUnreachable checks the parts the TUI wrote, then copies the golden's parts into the
// saved config so the rest of it is diffed as is.
func alignUnreachable(t *testing.T, h *apptest.Harness, scenario string, u unreachable) {
	t.Helper()
	if u.components == nil {
		return
	}
	repo, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(repo, "testdata", "golden", "base", scenario, "01-apply", "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := config.Parse(raw, catalog.ConfigOptions())
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.App.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Components, u.components) {
		t.Errorf("components = %v, want %v", got.Components, u.components)
	}
	got.Components = want.Components
	if err := h.App.SaveConfig(got); err != nil {
		t.Fatal(err)
	}
}

// seed writes the scenario's 00-seed files into the sandbox, as the golden replay does.
func seed(scenario string) func(testing.TB, *app.App) {
	return func(t testing.TB, a *app.App) {
		t.Helper()
		repo, err := golden.RepoRoot()
		if err != nil {
			t.Fatal(err)
		}
		base := filepath.Join(repo, "testdata", "golden", "base")
		f, err := os.Open(filepath.Join(base, scenario, "00-seed", "tree.txt"))
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		home := a.Paths().Home()
		paths := strings.NewReplacer("<HOME>", home, "<PROJECT>", a.Cwd)
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Split(sc.Text(), "\t")
			rel, ok := strings.CutPrefix(fields[0], "HOME/")
			if !ok || len(fields) != 3 {
				if fields[1] != "dir" {
					t.Fatalf("seed line %q not supported", sc.Text())
				}
				continue
			}
			data, err := os.ReadFile(filepath.Join(base, "_blobs", fields[2]))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "<STAMP") {
				t.Fatalf("seed blob %s holds a stamp token", fields[2])
			}
			p := filepath.Join(home, rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(paths.Replace(string(data))), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
	}
}
