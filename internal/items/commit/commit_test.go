package commit_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/commit"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type env struct {
	a    *app.App
	home string
	proj string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("posix paths")
	}
	home := t.TempDir()
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	a := app.New(p)
	a.Cwd = t.TempDir()
	return &env{a: a, home: home, proj: t.TempDir()}
}

func (e *env) cfg(project string, rts ...tiers.Runtime) config.Config {
	c := config.Default()
	c.Catalog = []config.Entry{{Item: commit.ID, Project: project, Runtimes: rts}}
	return c
}

func (e *env) install(t *testing.T, cfg config.Config) {
	t.Helper()
	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func parse(t *testing.T, text string) *jsonc.Value {
	t.Helper()
	v, errs := jsonc.Parse(text, nil)
	if len(errs) > 0 {
		t.Fatalf("parse settings: %v", errs)
	}
	return v
}

func get(t *testing.T, v *jsonc.Value, keys ...string) *jsonc.Value {
	t.Helper()
	for _, k := range keys {
		next, ok := v.Get(k)
		if !ok {
			t.Fatalf("no key %q", k)
		}
		v = next
	}
	return v
}

// scope is one place the item installs to.
type scope struct {
	name    string
	project func(e *env) string
}

var scopes = []scope{
	{"user", func(*env) string { return "" }},
	{"project", func(e *env) string { return e.proj }},
}

func key(project string) string { return catalog.EntryKey(commit.ID, project) }

func TestInstallUninstallPerRuntimeAndScope(t *testing.T) {
	for _, sc := range scopes {
		for _, rt := range tiers.Runtimes {
			t.Run(sc.name+"-"+string(rt), func(t *testing.T) {
				e := newEnv(t)
				project := sc.project(e)
				where := catalog.LayoutFor(e.a.Paths(), rt, project)
				skill := filepath.Join(where.Skills, "commit", "SKILL.md")
				ext := ".md"
				if rt == tiers.Codex {
					ext = ".toml"
				}
				agent := filepath.Join(where.Agents, "commit-writer"+ext)
				e.install(t, e.cfg(project, rt))
				if got := read(t, skill); !strings.Contains(got, "name: commit\n") || !strings.Contains(got, content.Call(rt, "commit-writer")) {
					t.Errorf("skill = %q", got)
				}
				if !exists(agent) {
					t.Errorf("agent %s not written", agent)
				}
				block := read(t, where.Instructions)
				if !strings.Contains(block, "## No AI attribution in commits or pull requests") {
					t.Errorf("instructions = %q", block)
				}
				settings := filepath.Join(e.a.Paths().ClaudeDir(), "settings.json")
				if project != "" {
					settings = filepath.Join(project, ".claude", "settings.json")
				}
				if rt == tiers.Claude != exists(settings) {
					t.Errorf("settings.json exists = %v for %s", exists(settings), rt)
				}
				if _, err := e.a.UninstallSelection(app.Selection{Key: key(project)}, false); err != nil {
					t.Fatal(err)
				}
				for _, p := range []string{skill, agent, settings} {
					if exists(p) {
						t.Errorf("%s remains after uninstall", p)
					}
				}
				if exists(where.Instructions) && strings.Contains(read(t, where.Instructions), "No AI attribution") {
					t.Error("block remains after uninstall")
				}
			})
		}
	}
}

func TestLegacyBlockReplacedInPlace(t *testing.T) {
	e := newEnv(t)
	where := catalog.LayoutFor(e.a.Paths(), tiers.Claude, "")
	const begin = "<!-- BEGIN claude-commit-skill: managed by install.sh, edits inside this block are overwritten -->"
	const end = "<!-- END claude-commit-skill -->"
	put(t, where.Instructions, "before\n\n"+begin+"\nold text\n"+end+"\n\nafter\n")
	e.install(t, e.cfg("", tiers.Claude))
	got := read(t, where.Instructions)
	if strings.Contains(got, "old text") || strings.Contains(got, "claude-commit-skill") {
		t.Errorf("legacy block remains: %q", got)
	}
	open := catalog.BlockMarkers("commit", false)[0]
	i, b, a := strings.Index(got, open), strings.Index(got, "before"), strings.Index(got, "after")
	if b >= i || i >= a || strings.Count(got, open) != 1 {
		t.Errorf("block not replaced in place: %q", got)
	}
}

func TestWriterAgentIsLowEffort(t *testing.T) {
	cases := map[tiers.Runtime]string{
		tiers.Claude:   "model: claude-haiku-5-5\n",
		tiers.OpenCode: "mode: subagent\n",
		tiers.Codex:    `model_reasoning_effort = "low"`,
		tiers.Pi:       "thinking: low\n",
	}
	for rt, want := range cases {
		t.Run(string(rt), func(t *testing.T) {
			e := newEnv(t)
			cfg := e.cfg("", rt)
			// A deep-effort fast rung must not change the writer's effort.
			tm := cfg.Tiers[rt]
			tm[tiers.Fast] = tiers.TierModel{Model: tm[tiers.Fast].Model, Effort: "high"}
			cfg.Tiers[rt] = tm
			e.install(t, cfg)
			where := catalog.LayoutFor(e.a.Paths(), rt, "")
			name := "commit-writer.md"
			if rt == tiers.Codex {
				name = "commit-writer.toml"
			}
			got := read(t, filepath.Join(where.Agents, name))
			if rt == tiers.Claude {
				want = "model: " + tm[tiers.Fast].Model + "\n"
			}
			if !strings.Contains(got, want) {
				t.Errorf("agent lacks %q:\n%s", want, got)
			}
			skill := read(t, filepath.Join(where.Skills, "commit", "SKILL.md"))
			if wantModel := "(" + catalog.ModelName(rt, tm, commit.WriterEffort, "") + ", low thinking)"; !strings.Contains(skill, wantModel) {
				t.Errorf("skill lacks %q", wantModel)
			}
		})
	}
}

func TestHookEntryIsExecForm(t *testing.T) {
	for _, sc := range scopes {
		t.Run(sc.name, func(t *testing.T) {
			e := newEnv(t)
			project := sc.project(e)
			e.install(t, e.cfg(project, tiers.Claude))
			settings := filepath.Join(e.a.Paths().ClaudeDir(), "settings.json")
			want := hookcmd.ShimPath(e.a.Paths())
			if project != "" {
				settings = filepath.Join(project, ".claude", "settings.json")
				want = "agi"
			}
			doc := parse(t, read(t, settings))
			groups := get(t, doc, "hooks", "PreToolUse")
			if len(groups.Items) != 1 {
				t.Fatalf("got %d PreToolUse groups", len(groups.Items))
			}
			if m := get(t, groups.Items[0], "matcher"); m.Str != "Bash" {
				t.Errorf("matcher = %q", m.Str)
			}
			entries := get(t, groups.Items[0], "hooks")
			if len(entries.Items) != 1 {
				t.Fatalf("got %d entries", len(entries.Items))
			}
			ent := entries.Items[0]
			if c := get(t, ent, "command"); c.Str != want {
				t.Errorf("command = %q, want %q", c.Str, want)
			}
			args := get(t, ent, "args")
			if len(args.Items) != 2 || args.Items[0].Str != "hook" || args.Items[1].Str != "commit-guard" {
				t.Errorf("args = %s", jsonc.Marshal(args))
			}
			if f := get(t, ent, "onFailure"); f.Str != "block" {
				t.Errorf("onFailure = %q", f.Str)
			}
			if _, ok := ent.Get("shell"); ok {
				t.Error("entry names a shell")
			}
			if exists(filepath.Join(filepath.Dir(settings), "hooks")) {
				t.Error("a hooks folder was written")
			}
			if project == "" && !exists(want) {
				t.Error("shim not written")
			}
			if get(t, doc, "includeCoAuthoredBy").Bool {
				t.Error("includeCoAuthoredBy is true")
			}
			if get(t, doc, "attribution", "commit").Str != "" || get(t, doc, "attribution", "pr").Str != "" {
				t.Error("attribution not emptied")
			}
		})
	}
}

func TestOpsLabelsAndOrder(t *testing.T) {
	e := newEnv(t)
	ctx := catalog.Context{Config: config.Default(), Paths: e.a.Paths()}
	entry := config.Entry{Item: commit.ID, Runtimes: []tiers.Runtime{tiers.Claude}}
	ops := commit.Item().Ops(ctx, entry, tiers.Claude)
	want := []string{
		"commit skill commit",
		"commit agent commit-writer (claude-haiku-5-5)",
		"commit instructions block",
		"PreToolUse hook (Bash) commit guard",
		`attribution.commit = ""`,
		`attribution.pr = ""`,
		"includeCoAuthoredBy = false",
	}
	if len(ops) != len(want) {
		t.Fatalf("got %d ops, want %d", len(ops), len(want))
	}
	for i, o := range ops {
		if o.Label != want[i] || o.Component != "catalog" || o.Runtime != tiers.Claude {
			t.Errorf("op %d = %s/%s/%s, want %s", i, o.Runtime, o.Component, o.Label, want[i])
		}
	}
	if n := len(commit.Item().Ops(ctx, entry, tiers.Codex)); n != 3 {
		t.Errorf("codex has %d ops, want 3", n)
	}
	if m := ops[2].Markers; len(m) != 2 || m[0] != catalog.BlockMarkers("commit", false) {
		t.Errorf("markers = %v", m)
	}
}

func TestProjectBlockNamesEveryRuntimeSharingTheFile(t *testing.T) {
	e := newEnv(t)
	e.install(t, e.cfg(e.proj, tiers.OpenCode, tiers.Codex, tiers.Pi))
	got := read(t, filepath.Join(e.proj, "AGENTS.md"))
	want := "the `commit-writer` agent (OpenCode: the task tool with the `commit-writer` agent; Codex: a spawned sub-agent with `commit-writer` as its role; Pi: the subagent tool with the `commit-writer` agent)"
	if strings.Count(got, want) != 1 {
		t.Errorf("AGENTS.md lacks the shared writer text:\n%s", got)
	}
	if strings.Count(got, "BEGIN agent-config:commit") != 1 {
		t.Errorf("block written %d times", strings.Count(got, "BEGIN agent-config:commit"))
	}
}

func TestInstructionsBlockSingleRuntime(t *testing.T) {
	got := commit.InstructionsBlock([]tiers.Runtime{tiers.Claude})
	if !strings.HasSuffix(got, "with the Agent tool with `subagent_type: \"commit-writer\"`, a cheap low-thinking agent, so the diff stays out of this session.") {
		t.Errorf("block = %q", got)
	}
}

func TestOutputs(t *testing.T) {
	outs := commit.Outputs()
	if err := content.CheckOutputs("commit", outs); err != nil {
		t.Fatal(err)
	}
	if len(outs) != 3 {
		t.Errorf("got %d outputs, want 3", len(outs))
	}
}
