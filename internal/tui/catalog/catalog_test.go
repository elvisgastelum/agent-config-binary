package tuicatalog_test

import (
	"encoding/json"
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
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"

	_ "github.com/elvisgastelum/agent-config/internal/items/all"
	_ "github.com/elvisgastelum/agent-config/internal/tui/catalog"
)

const menu = "What do you want to do?"

// itemIndex is the position of the item in the Catalog list.
func itemIndex(t testing.TB, id string) int {
	t.Helper()
	for i, it := range catalog.Items() {
		if it.ID == id {
			return i
		}
	}
	t.Fatalf("no catalog item %q", id)
	return 0
}

// openItem opens Catalog and picks the item.
func openItem(t testing.TB, h *apptest.Harness, id string) {
	t.Helper()
	h.Press("enter")
	h.WaitFor("Which catalog item?")
	h.Press("home")
	for range itemIndex(t, id) {
		h.Press("down")
	}
	h.Press("enter")
}

// pickRuntimes toggles the options of a multiselect so that exactly want is selected, then submits.
func pickRuntimes(h *apptest.Harness, options []tiers.Runtime, initial, want []tiers.Runtime) {
	h.Press("home")
	for _, rt := range options {
		if slices.Contains(initial, rt) != slices.Contains(want, rt) {
			h.Press(" ")
		}
		h.Press("down")
	}
	h.Press("enter")
}

func supported(it catalog.Item) []tiers.Runtime {
	var out []tiers.Runtime
	for _, rt := range tiers.Runtimes {
		if it.Supports(rt) {
			out = append(out, rt)
		}
	}
	return out
}

func initialRuntimes(h *apptest.Harness, it catalog.Item, project string) []tiers.Runtime {
	return catalog.DefaultsFor(it, project, h.App.Context(config.Default()), h.App.DetectedRuntimes).Runtimes
}

func ctrlU(h *apptest.Harness) { h.TM.Send(tea.KeyMsg{Type: tea.KeyCtrlU}) }

type scenario struct {
	Name     string   `json:"name"`
	Item     string   `json:"item"`
	Scope    string   `json:"scope"`
	Runtimes []string `json:"runtimes"`
	Settings []string `json:"settings"`
	Seed     []any    `json:"seed"`
}

func loadScenarios(t *testing.T) []scenario {
	t.Helper()
	repo, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	paths, err := filepath.Glob(filepath.Join(repo, "testdata", "golden", "base", "*", "scenario.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no scenarios: %v", err)
	}
	var out []scenario
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var s scenario
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(p), "01-apply", "config.json")); err != nil {
			s.Seed = []any{"refusal"}
		}
		out = append(out, s)
	}
	return out
}

func TestCatalogMatchesGolden(t *testing.T) {
	for _, sc := range loadScenarios(t) {
		t.Run(sc.Name, func(t *testing.T) {
			switch {
			case len(sc.Seed) > 0:
				t.Skip("seeded takeover or CLI refusal scenario: replayed by the CLI goldens")
			case sc.Item == config.LadderItem && (sc.Scope == "project" || len(sc.Settings) > 0):
				t.Skip("ladder parts, models and project scope belong to the model ladder TUI")
			}
			t.Parallel()
			it, ok := catalog.Lookup(sc.Item)
			if !ok {
				t.Fatalf("no item %q", sc.Item)
			}
			h := apptest.Start(t, apptest.Options{})
			openItem(t, h, sc.Item)
			want := make([]tiers.Runtime, len(sc.Runtimes))
			for i, r := range sc.Runtimes {
				want[i] = tiers.Runtime(r)
			}
			project := ""
			if sc.Item == config.LadderItem {
				h.WaitFor("Configure which agents?")
				pickRuntimes(h, tiers.Runtimes, initialRuntimes(h, it, ""), want)
			} else {
				if !it.UserOnly {
					h.WaitFor("Install where?")
					if sc.Scope == "project" {
						project = h.Env.Project
						h.Press("down")
					}
					h.Press("enter")
				}
				if sc.Scope == "project" {
					h.WaitFor("Project directory")
					h.Press("enter")
				}
				if opts := supported(it); len(opts) > 1 {
					h.WaitFor("For which agents?")
					pickRuntimes(h, opts, initialRuntimes(h, it, project), want)
				}
				flags := map[string]string{}
				for i := 0; i+1 < len(sc.Settings); i += 2 {
					flags[strings.TrimPrefix(sc.Settings[i], "--")] = sc.Settings[i+1]
				}
				defaults := catalog.DefaultsFor(it, project, h.App.Context(config.Default()), h.App.DetectedRuntimes)
				for _, s := range it.Settings {
					h.WaitFor(s.Message)
					value, given := flags[s.Flag]
					if !given {
						value = s.Default
					}
					if s.Choices != nil {
						from := cmpOr(defaults.Settings[s.Key].Value, s.Default, s.Choices[0])
						for range max(slices.Index(s.Choices, from), 0) {
							h.Press("up")
						}
						for range max(slices.Index(s.Choices, value), 0) {
							h.Press("down")
						}
					} else {
						ctrlU(h)
						h.Press(value)
					}
					h.Press("enter")
				}
			}
			h.WaitFor("change(s)?")
			h.Press("enter")
			h.WaitFor("Applied")
			h.Press("esc")
			h.WaitFor(menu)
			h.Press("ctrl+c")
			h.Finish()
			if runtime.GOOS == "windows" {
				t.Skip("the Windows manifest.json records native backslash paths (<HOME>\\\\.pi\\\\agent...) in path and createdDirs where the Linux golden has forward slashes; apptest.DiffGolden normalises only the sandbox root prefix and its differences yaml does not list these scenarios, so the manifest cannot be compared")
			}
			h.DiffGolden(sc.Name, "01-apply")
		})
	}
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func TestRefusals(t *testing.T) {
	t.Run("kaneo without a URL", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{})
		openItem(t, h, "kaneo")
		h.WaitFor("Install where?")
		h.Press("enter")
		h.WaitFor("For which agents?")
		h.Press(" ", "enter")
		h.WaitFor("URL")
		h.Press("enter")
		h.WaitFor("Enter a value like https://kaneo.example.com")
		h.Press("ctrl+c")
		h.Finish()
	})
	t.Run("project directory that does not exist", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{})
		openItem(t, h, "continue")
		h.WaitFor("Install where?")
		h.Press("down", "enter")
		h.WaitFor("Project directory")
		ctrlU(h)
		h.Press(filepath.Join(h.Env.Root, "missing"), "enter")
		h.WaitFor("Enter an existing directory")
		h.Press("ctrl+c")
		h.Finish()
	})
	t.Run("no agent selected", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{})
		openItem(t, h, "continue")
		h.WaitFor("Install where?")
		h.Press("enter")
		h.WaitFor("For which agents?")
		h.Press("enter")
		h.WaitFor("Please select at least one option.")
		h.Press("ctrl+c")
		h.Finish()
	})
	t.Run("project removed before the plan", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{})
		dir := t.TempDir()
		openItem(t, h, "continue")
		h.WaitFor("Install where?")
		h.Press("down", "enter")
		h.WaitFor("Project directory")
		ctrlU(h)
		h.Press(dir, "enter")
		h.WaitFor("For which agents?")
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		h.Press("down", "down", " ", "enter")
		// The screen clips the long path: the full text is in what prints after quit.
		h.WaitFor("error: --project ")
		h.Press("esc")
		h.WaitFor(menu)
		h.Press("ctrl+c")
		if out, want := h.AfterQuit(), "error: --project "+dir+" is not a directory"; !strings.Contains(out, want) {
			t.Errorf("after quit lacks %q:\n%s", want, out)
		}
	})
}

// saveContinue saves a config with continue installed for codex at user scope, and applies it
// when apply is true.
func saveContinue(apply bool) func(testing.TB, *app.App) {
	return func(t testing.TB, a *app.App) {
		t.Helper()
		cfg := config.Default()
		cfg.Catalog = []config.Entry{{Item: "continue", Runtimes: []tiers.Runtime{"codex"}}}
		if apply {
			plan, err := a.BuildPlan(cfg, []string{catalog.EntryKey("continue", "")})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.Apply(cfg, plan); err != nil {
				t.Fatal(err)
			}
		}
		if err := a.SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReapply(t *testing.T) {
	t.Run("up to date", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{Setup: saveContinue(true)})
		h.Press("down", "enter")
		h.WaitFor("Everything is already up to date.")
		h.Press("esc")
		h.WaitFor(menu)
		h.Press("ctrl+c")
		out := h.AfterQuit()
		h.DiffGolden("continue-user-codex", "02-reapply")
		if !strings.Contains(out, "Everything is already up to date.") {
			t.Errorf("after quit:\n%s", out)
		}
	})
	t.Run("writes the saved items", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{Setup: saveContinue(false)})
		h.Press("down", "enter")
		h.WaitFor("change(s)?")
		h.Press("enter")
		h.WaitFor("Applied")
		h.Press("esc")
		h.WaitFor(menu)
		h.Press("ctrl+c")
		out := h.AfterQuit()
		h.DiffGolden("continue-user-codex", "02-reapply")
		for _, want := range []string{"Applied", "Restart running agent sessions"} {
			if !strings.Contains(out, want) {
				t.Errorf("after quit lacks %q:\n%s", want, out)
			}
		}
	})
	t.Run("reports a gone project", func(t *testing.T) {
		gone := filepath.Join(t.TempDir(), "gone")
		setup := func(t testing.TB, a *app.App) {
			saveContinue(true)(t, a)
			cfg, err := a.LoadConfig()
			if err != nil {
				t.Fatal(err)
			}
			cfg.Catalog = append(cfg.Catalog, config.Entry{Item: "continue", Project: gone, Runtimes: []tiers.Runtime{"codex"}})
			if err := a.SaveConfig(cfg); err != nil {
				t.Fatal(err)
			}
		}
		h := apptest.Start(t, apptest.Options{Setup: setup})
		h.Press("down", "enter")
		h.WaitFor("Everything is already up to date.")
		h.Press("esc")
		h.WaitFor(menu)
		h.Press("ctrl+c")
		out := h.AfterQuit()
		want := "continue: project directory " + gone + " is gone; skipped."
		if !strings.Contains(out, want) {
			t.Errorf("after quit lacks %q:\n%s", want, out)
		}
	})
	t.Run("esc at the confirm writes nothing", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{Setup: saveContinue(false)})
		h.Press("down", "enter")
		h.WaitFor("change(s)?")
		h.Press("esc")
		h.WaitFor(menu)
		h.Press("end", "enter")
		if code := h.Finish().ExitCode(); code != 0 {
			t.Errorf("exit code %d, want 0: esc did not return to the menu", code)
		}
		manifest := filepath.Join(h.Env.Home, ".local", "state", "agent-config", "manifest.json")
		if _, err := os.Stat(manifest); err == nil {
			t.Errorf("%s exists", manifest)
		}
	})
}

func TestEscBacksOut(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openItem(t, h, "continue")
	h.WaitFor("Install where?")
	h.Press("esc")
	h.WaitFor("Which catalog item?")
	h.Press("esc")
	h.WaitFor(menu)
	// The Exit entry only quits with code 0 when the menu is showing.
	h.Press("end", "enter")
	if code := h.Finish().ExitCode(); code != 0 {
		t.Errorf("exit code %d, want 0: esc did not return to the menu", code)
	}
}

func TestDecliningChangesNothing(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openItem(t, h, "continue")
	h.WaitFor("Install where?")
	h.Press("enter")
	h.WaitFor("For which agents?")
	h.Press("down", "down", " ", "enter")
	h.WaitFor("change(s)?")
	h.Press("n")
	h.WaitFor("Nothing changed.")
	h.Press("esc")
	h.WaitFor(menu)
	h.Press("ctrl+c")
	out := h.AfterQuit()
	if !strings.Contains(out, "Nothing changed.") {
		t.Errorf("after quit:\n%s", out)
	}
	if _, err := os.Stat(h.App.Paths().ConfigPath()); err == nil {
		t.Error("config.json was saved")
	}
}

func TestAccessible(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Accessible: true})
	h.Press("enter")
	h.WaitFor("Which catalog item?")
	view := h.Model.View()
	if !strings.Contains(view, "> ") || strings.Contains(view, "\x1b[") || strings.Contains(view, "›") {
		t.Errorf("select view is not accessible:\n%q", view)
	}
	openItemFromList(t, h, "continue")
	h.WaitFor("Install where?")
	h.Press("enter")
	h.WaitFor("For which agents?")
	view = h.Model.View()
	if !strings.Contains(view, "[ ]") || strings.Contains(view, "◻") || strings.Contains(view, "›") {
		t.Errorf("multiselect view is not accessible:\n%q", view)
	}
	h.Press("ctrl+c")
	h.Finish()
}

// openItemFromList picks the item in the Catalog list already open.
func openItemFromList(t testing.TB, h *apptest.Harness, id string) {
	t.Helper()
	h.Press("home")
	for range itemIndex(t, id) {
		h.Press("down")
	}
	h.Press("enter")
}
