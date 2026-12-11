package t3_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/t3"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// comboStep is a recorded step's command: what the TypeScript CLI was asked to do.
type comboStep struct {
	verb     string // install, uninstall or status
	item     string
	project  bool
	runtimes []tiers.Runtime
	url      string
	json     bool
}

// parseCmd reads a step's cmd file, "agent-config <verb> [<item>] [--project <PROJECT>]
// [--runtime R] [--url U] [--yes] [--json]".
func parseCmd(t *testing.T, line string) comboStep {
	t.Helper()
	f := strings.Fields(line)
	if len(f) < 2 || f[0] != "agent-config" {
		t.Fatalf("cannot read cmd %q", line)
	}
	s := comboStep{verb: f[1]}
	for i := 2; i < len(f); i++ {
		switch f[i] {
		case "--project":
			i++
			s.project = true
		case "--runtime":
			i++
			s.runtimes = append(s.runtimes, tiers.Runtime(f[i]))
		case "--url":
			i++
			s.url = f[i]
		case "--json":
			s.json = true
		case "--yes":
		default:
			if strings.HasPrefix(f[i], "-") || s.item != "" {
				t.Fatalf("cmd %q: unexpected %q", line, f[i])
			}
			s.item = f[i]
		}
	}
	return s
}

func TestGoldenCombo(t *testing.T) {
	for _, name := range []string{"combo-t3-composed-user-claude", "combo-t3-first-project-codex"} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(name, "-user-") {
				t.Skip("Windows gap: the user-scope brief and continue skill text names the briefs folder as the absolute C:\\... path, not ~/.local/state/agent-config/briefs, because briefDirText (internal/items/brief/brief.go) abbreviates only a path under home+\"/\" (RIG-110)")
			}
			replayCombo(t, name)
		})
	}
}

// targetSkills are the skills the t3 composer adds its lines to.
var targetSkills = []string{content.Continue, content.Brief, "planning", content.KaneoItem + "-work-tracking"}

// replayCombo replays every step of a seeded combo flow: the install and uninstall commands
// through the app (an install plans only its own entry, so the composer re-renders the targets),
// the status command only for its recorded tree, which it has none of.
func replayCombo(t *testing.T, name string) {
	dir := filepath.Join(goldenSeeded, name)
	var sc struct{ Steps []string }
	readJSON(t, filepath.Join(dir, "scenario.json"), &sc)
	e := newEnv(t)
	cfg := cfgWith()

	// What Go does differently from the recorded TypeScript run, each skipped in both trees.
	skip := map[string]bool{}
	// The user-scope hook shim: the Go app writes it for exec-form hooks, TypeScript has none.
	for _, k := range shimKeys(e) {
		skip[k] = true
	}
	// The TypeScript guard scripts: Go runs `agi hook <name>` from settings.json instead.
	for _, p := range []string{"HOME", "PROJECT"} {
		for _, k := range []string{
			"/.claude/hooks/", "/.claude/hooks/agent-config/",
			"/.claude/hooks/agent-config/brief-guard.mjs", "/.claude/hooks/agent-config/planning-guard.mjs",
		} {
			skip[p+k] = true
		}
	}
	// settings.json holds the hook in exec form in Go; only its existence is compared.
	settings := []string{"HOME/.claude/settings.json", "PROJECT/.claude/settings.json"}
	for _, k := range settings {
		skip[k] = true
	}

	for _, step := range sc.Steps {
		cmdRaw, err := os.ReadFile(filepath.Join(dir, step, "cmd"))
		if err != nil {
			t.Fatal(err)
		}
		cmd := parseCmd(t, strings.TrimSpace(string(cmdRaw)))
		label := name + "/" + step
		switch cmd.verb {
		case "install":
			entry := config.Entry{Item: cmd.item, Runtimes: cmd.runtimes}
			if cmd.project {
				entry.Project = e.proj
			}
			if cmd.url != "" {
				entry.Settings.Set("url", cmd.url)
			}
			key := catalog.EntryKey(entry.Item, entry.Project)
			if i := slices.IndexFunc(cfg.Catalog, func(x config.Entry) bool {
				return catalog.EntryKey(x.Item, x.Project) == key
			}); i >= 0 {
				cfg.Catalog[i] = entry
			} else {
				cfg.Catalog = append(cfg.Catalog, entry)
			}
			if cmd.json {
				plan, err := e.a.BuildPlan(cfg, []string{key})
				if err != nil {
					t.Fatal(err)
				}
				for _, o := range plan.Ops {
					if o.Action != ops.ActionUnchanged && o.Action != ops.ActionSkip {
						t.Errorf("%s: re-apply plans %s %s (%s)", label, o.Action, o.Op.Path, o.Reason)
					}
				}
			}
			install(t, e, cfg, []string{key})
		case "uninstall":
			project := ""
			if cmd.project {
				project = e.proj
			}
			key := catalog.EntryKey(cmd.item, project)
			uninstall(t, e, key)
			// The CLI forgets the entry; the app saved the config, so reload it.
			loaded, err := e.a.LoadConfig()
			if err != nil {
				t.Fatal(err)
			}
			cfg = loaded
		case "status":
			// Read-only: its stdout is the CLI's concern and no tree is recorded.
		default:
			t.Fatalf("%s: unknown command %q", label, cmd.verb)
		}

		treeFile := filepath.Join(dir, step, "tree.txt")
		if _, err := os.Stat(treeFile); err != nil {
			if cmd.verb != "status" {
				t.Errorf("%s: no recorded tree: %v", label, err)
			}
			continue
		}
		want := parseTree(t, treeFile)
		got := e.goTree(t)
		compareTree(t, e, goldenSeeded, name, step, want, got, skip)
		for _, k := range settings {
			_, w := want[k]
			_, g := got[k]
			if w != g {
				t.Errorf("%s/%s: golden has it %v, Go has it %v", label, k, w, g)
			}
		}
		for k := range got {
			if strings.HasSuffix(k, ".mjs") {
				t.Errorf("%s/%s: Go wrote a guard script", label, k)
			}
		}
		checkT3Sections(t, e, label, cfg, got)
	}
}

// checkT3Sections asserts the T3 Code section is in the continue, brief, planning and kaneo
// skills exactly while the t3 item is installed at the same scope.
func checkT3Sections(t *testing.T, e *env, label string, cfg config.Config, got tree) {
	t.Helper()
	installed := map[string]bool{"HOME": false, "PROJECT": false}
	for _, en := range cfg.Catalog {
		if en.Item == t3.ID {
			scope := "HOME"
			if en.Project != "" {
				scope = "PROJECT"
			}
			installed[scope] = true
		}
	}
	for k, g := range got {
		if g.file == "" || !strings.HasSuffix(k, "/SKILL.md") {
			continue
		}
		parts := strings.Split(k, "/")
		if !slices.Contains(targetSkills, parts[len(parts)-2]) {
			continue
		}
		b, err := os.ReadFile(g.file)
		if err != nil {
			t.Fatal(err)
		}
		has := strings.Contains(string(b), content.T3SectionHeading)
		if want := installed[parts[0]]; has != want {
			t.Errorf("%s/%s: T3 Code section present = %v, want %v", label, k, has, want)
		}
	}
}
