package t3_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/t3"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Ports of tests/t3.test.ts. The TS tests drive the CLI; these drive internal/app the way the
// CLI does: the entry is added to the config, only its key is planned and applied, and an
// uninstall goes through UninstallSelection.

const (
	section = "## In T3 Code"
	gate    = "Only when the `t3-code` MCP tools are available"
)

var allRuntimes = []tiers.Runtime{tiers.Claude, tiers.OpenCode, tiers.Codex, tiers.Pi}

// t3Env is a sandbox with the config the CLI would have saved so far.
type t3Env struct {
	*env
	cfg config.Config
}

func newT3Env(t *testing.T) *t3Env { return &t3Env{env: newEnv(t), cfg: cfgWith()} }

// run adds or replaces the entry and installs only its key, as `install <item> --yes` does. It
// returns the plan and whether the apply changed anything.
func (s *t3Env) run(t *testing.T, item, project string, runtimes []tiers.Runtime, settings ...string) (app.Plan, bool) {
	t.Helper()
	entry := config.Entry{Item: item, Project: project, Runtimes: runtimes}
	for i := 0; i+1 < len(settings); i += 2 {
		entry.Settings.Set(settings[i], settings[i+1])
	}
	key := catalog.EntryKey(item, project)
	if i := slices.IndexFunc(s.cfg.Catalog, func(x config.Entry) bool {
		return catalog.EntryKey(x.Item, x.Project) == key
	}); i >= 0 {
		s.cfg.Catalog[i] = entry
	} else {
		s.cfg.Catalog = append(s.cfg.Catalog, entry)
	}
	plan, err := s.a.BuildPlan(s.cfg, []string{key})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s.a.Apply(s.cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
	return plan, res.Applied
}

// remove is `uninstall <item> [--project]`; the config reloads as the CLI would read it.
func (s *t3Env) remove(t *testing.T, item, project string) {
	t.Helper()
	uninstall(t, s.env, catalog.EntryKey(item, project))
	cfg, err := s.a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	s.cfg = cfg
}

func (s *t3Env) path(rel ...string) string { return filepath.Join(append([]string{s.home}, rel...)...) }

func read(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(t *testing.T, file string) bool {
	t.Helper()
	_, err := os.Stat(file)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func mustContain(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q", what, w)
		}
	}
}

func mustNotContain(t *testing.T, what, text string, bads ...string) {
	t.Helper()
	for _, b := range bads {
		if strings.Contains(text, b) {
			t.Errorf("%s holds %q", what, b)
		}
	}
}

func (s *t3Env) skill(rt tiers.Runtime) string {
	return s.path(map[tiers.Runtime]string{
		tiers.Claude: ".claude", tiers.OpenCode: ".config/opencode", tiers.Codex: ".codex", tiers.Pi: ".pi/agent",
	}[rt], "skills/t3-code/SKILL.md")
}

func (s *t3Env) action(name string) string { return s.path(".claude/skills", name, "SKILL.md") }

// items is the sorted distinct item keys a plan touches. The hook shim is not a catalog item:
// Go writes it for the exec-form hooks the TypeScript CLI has none of, so it is left out.
func items(plan app.Plan) []string {
	var out []string
	for _, o := range plan.Ops {
		if o.Op.Item != "" && o.Op.Item != hookcmd.ShimItem && o.Action != ops.ActionRemove && !slices.Contains(out, o.Op.Item) {
			out = append(out, o.Op.Item)
		}
	}
	slices.Sort(out)
	return out
}

func TestT3(t *testing.T) {
	t.Run("install t3-code-integration adds the skill and the gated block for every runtime", func(t *testing.T) {
		s := newT3Env(t)
		_, applied := s.run(t, t3.ID, "", allRuntimes)
		if !applied {
			t.Error("install did not apply")
		}
		for _, rt := range allRuntimes {
			text := read(t, s.skill(rt))
			mustContain(t, string(rt)+" skill", text, "name: t3-code", gate, "`delegate_task` with `isolation:\"worktree\"`")
		}
		mustContain(t, "claude skill", read(t, s.skill(tiers.Claude)), "the `AskUserQuestion` tool", "`html_render`")
		mustContain(t, "opencode skill", read(t, s.skill(tiers.OpenCode)), "the `question` tool")
		mustContain(t, "codex skill", read(t, s.skill(tiers.Codex)), "the `request_user_input` tool")
		mustContain(t, "pi skill", read(t, s.skill(tiers.Pi)), "otherwise one message with numbered options")

		for _, file := range []string{".claude/CLAUDE.md", ".config/opencode/AGENTS.md", ".codex/AGENTS.md", ".pi/agent/AGENTS.md"} {
			mustContain(t, file, read(t, s.path(file)), "<!-- BEGIN agent-config:t3-code-integration", section, gate)
		}
	})

	t.Run("without the item the actions keep their text: no T3 Code lines", func(t *testing.T) {
		s := newT3Env(t)
		for _, item := range []string{"continue", "brief", "planning"} {
			s.run(t, item, "", []tiers.Runtime{tiers.Claude})
		}
		for _, name := range []string{"continue", "brief", "planning"} {
			mustNotContain(t, name, read(t, s.action(name)), section, "t3-code")
		}
		mustContain(t, "continue", read(t, s.action("continue")), "git worktree add -b <branch> <path>")
	})

	t.Run("installing the item re-renders continue, brief and planning at its scope", func(t *testing.T) {
		s := newT3Env(t)
		for _, item := range []string{"continue", "brief", "planning"} {
			s.run(t, item, "", []tiers.Runtime{tiers.Claude})
		}
		before := read(t, s.action("continue"))

		plan, _ := s.run(t, t3.ID, "", []tiers.Runtime{tiers.Claude})
		want := []string{"brief@user", "continue@user", "planning@user", t3.ID + "@user"}
		if got := items(plan); !slices.Equal(got, want) {
			t.Errorf("plan items = %v, want %v", got, want)
		}

		cont := read(t, s.action("continue"))
		if !strings.HasPrefix(cont, strings.TrimRight(before, " \t\r\n")) {
			t.Error("continue no longer starts with its plain text")
		}
		mustContain(t, "continue", cont, section, "`isolation:\"worktree\"`, `role:\"implementation\"`", "skip `git worktree remove`", "`link_pull_request`")
		mustContain(t, "brief", read(t, s.action("brief")), "`t3_thread_launch` with the brief as `message`")
		planning := read(t, s.action("planning"))
		mustContain(t, "planning", planning, section, "Never `delegate_task`, `t3_thread_launch`")
		for _, name := range []string{"continue", "brief", "planning"} {
			mustContain(t, name, read(t, s.action(name)), "`AskUserQuestion`")
		}
	})

	t.Run("an action installed after the item gets its T3 Code lines", func(t *testing.T) {
		s := newT3Env(t)
		s.run(t, t3.ID, "", []tiers.Runtime{tiers.Claude})
		s.run(t, "continue", "", []tiers.Runtime{tiers.Claude})
		mustContain(t, "continue", read(t, s.action("continue")), section)
	})

	t.Run("uninstalling the item removes its files and the actions' T3 Code lines", func(t *testing.T) {
		s := newT3Env(t)
		s.run(t, "continue", "", []tiers.Runtime{tiers.Claude})
		plain := read(t, s.action("continue"))
		s.run(t, t3.ID, "", []tiers.Runtime{tiers.Claude})
		mustContain(t, "continue", read(t, s.action("continue")), section)

		s.remove(t, t3.ID, "")
		if exists(t, s.skill(tiers.Claude)) {
			t.Error("the t3-code skill remains")
		}
		// The item created CLAUDE.md, so uninstalling removes it.
		if exists(t, s.path(".claude/CLAUDE.md")) {
			t.Error("CLAUDE.md remains")
		}
		if got := read(t, s.action("continue")); got != plain {
			t.Errorf("continue differs from its plain text:\n%s", got)
		}
		// `status --json` reports every entry ok: nothing is left to change.
		plan, err := s.a.BuildPlan(s.cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range plan.Ops {
			if o.Action != ops.ActionUnchanged && o.Action != ops.ActionSkip {
				t.Errorf("after uninstall the plan has %s %s", o.Action, o.Op.Path)
			}
		}
	})

	t.Run("a project-scope item leaves the user-scope actions alone", func(t *testing.T) {
		s := newT3Env(t)
		project := filepath.Join(s.home, "repo")
		if err := os.MkdirAll(filepath.Join(project, ".git"), 0o755); err != nil {
			t.Fatal(err)
		}
		claude := []tiers.Runtime{tiers.Claude}
		s.run(t, "continue", "", claude)
		s.run(t, "continue", project, claude)
		s.run(t, t3.ID, project, claude)
		mustNotContain(t, "user continue", read(t, s.action("continue")), section)
		mustContain(t, "project continue", read(t, filepath.Join(project, ".claude/skills/continue/SKILL.md")), section)
		mustContain(t, "project t3-code skill", read(t, filepath.Join(project, ".claude/skills/t3-code/SKILL.md")), "name: t3-code")
	})

	t.Run("kaneo's skill gets T3 Code lines only when the item is installed at its scope", func(t *testing.T) {
		s := newT3Env(t)
		kaneo := s.action("kaneo-work-tracking")
		claude := []tiers.Runtime{tiers.Claude}
		s.run(t, content.KaneoItem, "", claude, "url", "https://kaneo.example.com")
		plain := read(t, kaneo)
		mustNotContain(t, "kaneo skill", plain, section)

		plan, _ := s.run(t, t3.ID, "", claude)
		if !slices.Contains(items(plan), "kaneo@user") {
			t.Errorf("plan items = %v, lack kaneo@user", items(plan))
		}
		text := read(t, kaneo)
		if !strings.HasPrefix(text, strings.TrimRight(plain, " \t\r\n")) {
			t.Error("kaneo skill no longer starts with its plain text")
		}
		mustContain(t, "kaneo skill", text, section, "`t3_thread_update`", "`link_pull_request`", "`t3_thread_organize`", "`write_pull_request_guides`")

		s.remove(t, t3.ID, "")
		if got := read(t, kaneo); got != plain {
			t.Errorf("kaneo skill differs from its plain text:\n%s", got)
		}
	})

	t.Run("/continue waits for a running ticket thread before taking the ticket over", func(t *testing.T) {
		s := newT3Env(t)
		s.run(t, "continue", "", []tiers.Runtime{tiers.Claude})
		s.run(t, t3.ID, "", []tiers.Runtime{tiers.Claude})
		mustContain(t, "continue", read(t, s.action("continue")), "`t3_thread_wait`")
	})

	// The TS test "the brief guard's thread tools are listed in the README" reads README.md of
	// the TypeScript repo. The Go repo has no such README listing; the guard's tool list is
	// held by the brief item's tests.
}
