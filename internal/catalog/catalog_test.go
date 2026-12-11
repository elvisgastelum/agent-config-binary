package catalog

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const goldenBase = "../../testdata/golden/base"

func testPaths() paths.Paths {
	return paths.New(map[string]string{"HOME": "/h"}, paths.Posix(), func() string { return "/h" })
}

// withRegistry empties the registry for a test and restores it afterwards.
func withRegistry(t *testing.T) {
	t.Helper()
	oi, ob, oc := registered, byID, composers
	registered, byID, composers = nil, map[string]Item{}, nil
	t.Cleanup(func() { registered, byID, composers = oi, ob, oc })
}

func noOps(Context, config.Entry, tiers.Runtime) []manifest.Op { return nil }

func TestEntryKeys(t *testing.T) {
	if EntryKey("kaneo", "") != "kaneo@user" || EntryKey("kaneo", "/repo") != "kaneo@/repo" {
		t.Fatal("EntryKey")
	}
	for _, c := range []struct{ key, item, project string }{
		{"kaneo@user", "kaneo", ""},
		{"kaneo@/repo", "kaneo", "/repo"},
		{"a@b@c", "a", "b@c"},
		{"abc", "ab", "abc"},
		{"", "", ""},
	} {
		item, project := ParseEntryKey(c.key)
		if item != c.item || project != c.project {
			t.Errorf("ParseEntryKey(%q) = %q, %q; want %q, %q", c.key, item, project, c.item, c.project)
		}
	}
	if ScopeLabel("") != "user" || ScopeLabel("/r") != "project /r" {
		t.Fatal("ScopeLabel")
	}
}

func TestOneOfAndExample(t *testing.T) {
	n := OneOf("yes", "no")
	if v, ok := n(" Yes "); v != "yes" || !ok {
		t.Errorf("got %q %v", v, ok)
	}
	if _, ok := n("maybe"); ok {
		t.Error("maybe accepted")
	}
	if got := SettingExample(Setting{Choices: []string{"a", "b"}}); got != "one of a, b" {
		t.Error(got)
	}
	if got := SettingExample(Setting{Placeholder: "x"}); got != "a value like x" {
		t.Error(got)
	}
	if got := SettingExample(Setting{Choices: []string{}}); got != "one of " {
		t.Error(got)
	}
}

func TestJSTrim(t *testing.T) {
	if got := jsTrim("\ufeff  x\u0085 \n"); got != "x\u0085" {
		t.Errorf("%q", got)
	}
	if got := jsTrimEnd(" x \n\t"); got != " x" {
		t.Errorf("%q", got)
	}
}

func TestLayoutFor(t *testing.T) {
	p := testPaths()
	user := map[tiers.Runtime][3]string{
		tiers.Claude:   {"/h/.claude/skills", "/h/.claude/agents", "/h/.claude/CLAUDE.md"},
		tiers.OpenCode: {"/h/.config/opencode/skills", "/h/.config/opencode/agents", "/h/.config/opencode/AGENTS.md"},
		tiers.Codex:    {"/h/.codex/skills", "/h/.codex/agents", "/h/.codex/AGENTS.md"},
		tiers.Pi:       {"/h/.pi/agent/skills", "/h/.pi/agent/agents", "/h/.pi/agent/AGENTS.md"},
	}
	project := map[tiers.Runtime][3]string{
		tiers.Claude:   {"/r/.claude/skills", "/r/.claude/agents", "/r/CLAUDE.md"},
		tiers.OpenCode: {"/r/.opencode/skills", "/r/.opencode/agents", "/r/AGENTS.md"},
		tiers.Codex:    {"/r/.agents/skills", "/r/.codex/agents", "/r/AGENTS.md"},
		tiers.Pi:       {"/r/.pi/skills", "/r/.pi/agents", "/r/AGENTS.md"},
	}
	for _, r := range tiers.Runtimes {
		if got := LayoutFor(p, r, ""); got != (Layout{filepath.FromSlash(user[r][0]), filepath.FromSlash(user[r][1]), filepath.FromSlash(user[r][2])}) {
			t.Errorf("user %s: %+v", r, got)
		}
		if got := LayoutFor(p, r, "/r"); got != (Layout{filepath.FromSlash(project[r][0]), filepath.FromSlash(project[r][1]), filepath.FromSlash(project[r][2])}) {
			t.Errorf("project %s: %+v", r, got)
		}
	}
}

func TestBlockMarkers(t *testing.T) {
	const note = "managed by agent-config, edits inside this block are overwritten"
	if m := BlockMarkers("x", false); m != [2]string{"<!-- BEGIN agent-config:x: " + note + " -->", "<!-- END agent-config:x -->"} {
		t.Error(m)
	}
	if m := BlockMarkers("x", true); m != [2]string{"# BEGIN agent-config:x: " + note, "# END agent-config:x"} {
		t.Error(m)
	}
}

func TestModelName(t *testing.T) {
	cl := tiers.DefaultTierMap(tiers.Claude)
	if got := ModelName(tiers.Claude, cl, "", ""); got != "claude-haiku-5-5" {
		t.Error(got)
	}
	if got := ModelName(tiers.Claude, cl, "", tiers.Deep); got != "claude-opus-5-5" {
		t.Error(got)
	}
	cx := tiers.DefaultTierMap(tiers.Codex)
	if got := ModelName(tiers.Codex, cx, "", ""); got != "session model, low effort" {
		t.Error(got)
	}
	// An unset effort is the fast rung's even for another tier.
	if got := ModelName(tiers.Codex, cx, "", tiers.Deep); got != "session model, low effort" {
		t.Error(got)
	}
	if got := ModelName(tiers.Codex, cx, tiers.EffortHigh, tiers.Fast); got != "session model, high effort" {
		t.Error(got)
	}
	if got := ModelName(tiers.Claude, cl, tiers.EffortHigh, tiers.Fast); got != "claude-haiku-5-5" {
		t.Error(got)
	}
}

func TestTomlMultiline(t *testing.T) {
	got := tomlMultiline("a\\b\"\"\"c\r\x01")
	want := "\"\"\"\na\\\\b\"\"\\\"c\\r\\u0001\"\"\""
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func goldenFile(t *testing.T, scenario, treePath string) string {
	t.Helper()
	tree, err := os.ReadFile(filepath.Join(goldenBase, scenario, "01-apply", "tree.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(tree), "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 3 && f[0] == treePath {
			b, err := os.ReadFile(filepath.Join(goldenBase, "_blobs", f[2]))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("%s not in %s tree", treePath, scenario)
	return ""
}

func unquote(t *testing.T, s string) string {
	t.Helper()
	v, errs := jsonc.Parse(s, nil)
	if len(errs) > 0 || v.Kind != jsonc.String {
		t.Fatalf("bad string %s", s)
	}
	return v.Str
}

func TestRenderAgentGolden(t *testing.T) {
	suffix := "\n\n" + content.TeamSection() + "\n"
	cases := []struct {
		runtime tiers.Runtime
		file    string
	}{
		{tiers.Claude, "HOME/.claude/agents/kaneo-scribe.md"},
		{tiers.OpenCode, "HOME/.config/opencode/agents/kaneo-scribe.md"},
		{tiers.Codex, "HOME/.codex/agents/kaneo-scribe.toml"},
		{tiers.Pi, "HOME/.pi/agent/agents/kaneo-scribe.md"},
	}
	for _, c := range cases {
		t.Run(string(c.runtime), func(t *testing.T) {
			golden := goldenFile(t, "kaneo-user-"+string(c.runtime), c.file)
			a := Agent{Name: "kaneo-scribe", CodexSandbox: "read-only"}
			var body string
			if c.runtime == tiers.Codex {
				const open = "developer_instructions = \"\"\"\n"
				i := strings.Index(golden, open)
				if i < 0 || !strings.HasSuffix(golden, "\"\"\"\n") {
					t.Fatal("unexpected codex layout")
				}
				body = golden[i+len(open) : len(golden)-len("\"\"\"\n")]
				if strings.Contains(body, `\`) {
					t.Fatal("body has escapes")
				}
			} else {
				i := strings.Index(golden[4:], "\n---\n\n")
				if i < 0 {
					t.Fatal("no frontmatter end")
				}
				body = golden[4+i+len("\n---\n\n"):]
			}
			if !strings.HasSuffix(body, suffix) {
				t.Fatal("team suffix missing")
			}
			a.Body = strings.TrimSuffix(body, suffix)
			for _, line := range strings.Split(golden, "\n") {
				switch {
				case strings.HasPrefix(line, "description: "):
					a.Description = unquote(t, strings.TrimPrefix(line, "description: "))
				case strings.HasPrefix(line, "description = "):
					a.Description = unquote(t, strings.TrimPrefix(line, "description = "))
				case strings.HasPrefix(line, "tools: "):
					a.ClaudeTools = strings.Split(strings.TrimPrefix(line, "tools: "), ", ")
				}
			}
			a.OpencodeDeny = []string{"edit", "bash", "task"}
			a.PiTools = []string{"tool_search"}
			path, got := RenderAgent(c.runtime, "/h/agents", tiers.DefaultTierMap(c.runtime), a)
			if got != golden {
				t.Errorf("content differs from golden")
			}
			if !strings.HasSuffix(path, "kaneo-scribe.md") && !strings.HasSuffix(path, "kaneo-scribe.toml") {
				t.Error(path)
			}
			if c.runtime == tiers.Codex != strings.HasSuffix(path, ".toml") {
				t.Error(path)
			}
		})
	}
}

func TestRenderAgentTierAndEffort(t *testing.T) {
	a := Agent{
		Name: "x", Description: "d", Body: "b", Tier: tiers.Deep, Effort: tiers.EffortMedium,
		ClaudeTools: []string{"Read"}, OpencodeDeny: []string{"edit"},
		CodexSandbox: "workspace-write", PiTools: []string{"read"},
	}
	team := content.TeamSection()
	body := "b\n\n" + team + "\n"
	cases := []struct {
		runtime tiers.Runtime
		path    string
		want    string
	}{
		{tiers.Claude, "/a/x.md", "---\nname: x\ndescription: \"d\"\nmodel: claude-opus-5-5\ntools: Read\n---\n\n" + body},
		{tiers.OpenCode, "/a/x.md", "---\ndescription: \"d\"\nmode: subagent\nmodel: anthropic/claude-opus-5-5\npermission:\n  edit: deny\n---\n\n" + body},
		{tiers.Codex, "/a/x.toml", "name = \"x\"\ndescription = \"d\"\nmodel_reasoning_effort = \"medium\"\nsandbox_mode = \"workspace-write\"\ndeveloper_instructions = " + tomlMultiline(body) + "\n"},
		{tiers.Pi, "/a/x.md", "---\nname: x\ndescription: \"d\"\nmodel: anthropic/claude-opus-5-5\nthinking: medium\ntools:\n  - read\n---\n\n" + body},
	}
	for _, c := range cases {
		t.Run(string(c.runtime), func(t *testing.T) {
			path, got := RenderAgent(c.runtime, "/a", tiers.DefaultTierMap(c.runtime), a)
			if path != filepath.FromSlash(c.path) {
				t.Error(path)
			}
			if got != c.want {
				t.Errorf("content differs:\n got %q\nwant %q", got, c.want)
			}
		})
	}
	// An unset effort takes the rung's effort, deep's high on codex.
	unset := a
	unset.Effort = ""
	_, got := RenderAgent(tiers.Codex, "/a", tiers.DefaultTierMap(tiers.Codex), unset)
	if !strings.Contains(got, "model_reasoning_effort = \"high\"\n") {
		t.Error(got)
	}
}

func TestComposeOrdering(t *testing.T) {
	withRegistry(t)
	// Registered T3 first: Figma must still come first.
	RegisterComposer(Composer{Item: "t3-code-integration", Targets: []string{"continue"},
		Section: func(Context, config.Entry, string, tiers.Runtime) (string, bool) { return "T3", true }})
	RegisterComposer(Composer{Item: "figma-source-of-truth", Targets: []string{"continue"},
		Section: func(_ Context, e config.Entry, _ string, _ tiers.Runtime) (string, bool) {
			v, _ := e.Settings.Get("on")
			return "FIG", v == "yes"
		}})
	user := func(item string, s config.Settings) config.Entry {
		return config.Entry{Item: item, Runtimes: []tiers.Runtime{tiers.Claude}, Settings: s}
	}
	ctx := Context{Config: config.Config{Catalog: []config.Entry{
		user("t3-code-integration", nil),
		user("figma-source-of-truth", config.Settings{{Key: "on", Value: "yes"}}),
	}}}
	if got := Compose(ctx, "continue", "", tiers.Claude, "body\n"); got != "body\n\nFIG\n\nT3\n" {
		t.Errorf("%q", got)
	}
	if got := Compose(ctx, "continue", "/r", tiers.Claude, "body\n"); got != "body\n" {
		t.Errorf("project: %q", got)
	}
	if got := Compose(ctx, "continue", "", tiers.Codex, "body\n"); got != "body\n" {
		t.Errorf("runtime: %q", got)
	}
	if got := Compose(ctx, "brief", "", tiers.Claude, "body\n"); got != "body\n" {
		t.Errorf("target: %q", got)
	}
	ctx.Config.Catalog[1].Settings = config.Settings{{Key: "on", Value: "no"}}
	if got := Compose(ctx, "continue", "", tiers.Claude, "body\n"); got != "body\n\nT3\n" {
		t.Errorf("figma off: %q", got)
	}
}

func TestRegisterComposerPanics(t *testing.T) {
	withRegistry(t)
	sec := func(Context, config.Entry, string, tiers.Runtime) (string, bool) { return "", false }
	for name, c := range map[string]Composer{"empty": {Section: sec}, "nil": {Item: "x"}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			RegisterComposer(c)
		}()
	}
	RegisterComposer(Composer{Item: "x", Section: sec})
	defer func() {
		if recover() == nil {
			t.Error("duplicate: no panic")
		}
	}()
	RegisterComposer(Composer{Item: "x", Section: sec})
}

func TestWithComposed(t *testing.T) {
	withRegistry(t)
	keys := []string{"a@user", "a@user", "b@user"}
	if got := WithComposed(config.Config{}, keys); !reflect.DeepEqual(got, keys) {
		t.Errorf("%v", got)
	}
	RegisterComposer(Composer{Item: "t3-code-integration", Targets: []string{"continue", "brief"},
		Section: func(Context, config.Entry, string, tiers.Runtime) (string, bool) { return "", false }})
	if !IsComposer("t3-code-integration") || IsComposer("continue") {
		t.Error("IsComposer")
	}
	cfg := config.Config{Catalog: []config.Entry{
		{Item: "continue"}, {Item: "continue", Project: "/r"}, {Item: "brief"},
	}}
	got := WithComposed(cfg, []string{"t3-code-integration@user", "x@user"})
	want := []string{"t3-code-integration@user", "x@user", "continue@user", "brief@user"}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestRegistry(t *testing.T) {
	withRegistry(t)
	for _, id := range []string{"zzz", "kaneo", "model-ladder", "aaa"} {
		Register(Item{ID: id, Ops: noOps, UserOnly: id == "model-ladder"})
	}
	var ids []string
	for _, it := range Items() {
		ids = append(ids, it.ID)
	}
	if want := []string{"model-ladder", "kaneo", "zzz", "aaa"}; !slices.Equal(ids, want) {
		t.Errorf("%v", ids)
	}
	Items()[0] = Item{}
	if Items()[0].ID != "model-ladder" {
		t.Error("Items is not a copy")
	}
	if _, ok := Lookup("kaneo"); !ok {
		t.Error("Lookup")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("Lookup unknown")
	}
	opts := ConfigOptions()
	if len(opts.Items) != 4 || opts.Items[0] != (config.Item{ID: "model-ladder", UserOnly: true}) || opts.Items[1].UserOnly {
		t.Errorf("%+v", opts.Items)
	}
	if opts.Renames["kick-off"] != "brief" {
		t.Error("renames")
	}
	for name, it := range map[string]Item{"empty": {Ops: noOps}, "nil ops": {ID: "q"}, "dup": {ID: "kaneo", Ops: noOps}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			Register(it)
		}()
	}
}

func fileOp(path, content string) manifest.Op {
	return manifest.Op{Kind: manifest.KindFile, Path: path, Content: content}
}

func TestOps(t *testing.T) {
	withRegistry(t)
	live := t.TempDir()
	gone := filepath.Join(live, "gone")
	Register(Item{ID: "model-ladder", Ops: func(_ Context, _ config.Entry, r tiers.Runtime) []manifest.Op {
		return []manifest.Op{fileOp("/shared", "ladder-"+string(r))}
	}})
	Register(Item{ID: "kaneo", Ops: func(_ Context, _ config.Entry, r tiers.Runtime) []manifest.Op {
		return []manifest.Op{fileOp("/shared", "kaneo-"+string(r)), fileOp("/own-"+string(r), "x")}
	}})
	cfg := config.Config{Catalog: []config.Entry{
		{Item: "kaneo", Runtimes: []tiers.Runtime{tiers.Claude, tiers.Codex}},
		{Item: "kaneo", Project: gone, Runtimes: []tiers.Runtime{tiers.Claude}},
		{Item: "unknown", Runtimes: []tiers.Runtime{tiers.Claude}},
		{Item: "model-ladder", Runtimes: []tiers.Runtime{tiers.Claude, tiers.Pi}},
	}}
	ctx := Context{Config: cfg, Paths: testPaths()}
	ops := Ops(ctx, nil)
	var got []string
	for _, o := range ops {
		got = append(got, o.Item+" "+o.Path+" "+o.Content)
	}
	want := []string{
		"model-ladder@user /shared ladder-claude",
		"kaneo@user /own-claude x",
		"kaneo@user /own-codex x",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := Ops(ctx, []string{"kaneo@user"}); len(got) != 3 || got[0].Content != "kaneo-claude" {
		t.Errorf("filtered: %+v", got)
	}
	if got := Ops(ctx, []string{}); len(got) != 0 {
		t.Errorf("empty keys: %+v", got)
	}
	if got := Ops(ctx, []string{"kaneo@" + gone}); len(got) != 0 {
		t.Errorf("missing project: %+v", got)
	}
	if m := MissingProjects(cfg); len(m) != 1 || m[0].Project != gone {
		t.Errorf("%+v", m)
	}
	w := MissingProjectWarnings(cfg)
	wantW := "kaneo: project directory " + gone + " is gone; skipped. Run `agent-config uninstall kaneo --project " + gone + "` to forget it."
	if len(w) != 1 || w[0] != wantW {
		t.Errorf("%q", w)
	}
}

func TestDefaultsFor(t *testing.T) {
	item := Item{
		ID:       "svc",
		Settings: []Setting{{Key: "url"}},
		Discover: func(paths.Paths) map[string]string { return map[string]string{"url": "https://d.example.com"} },
		Ops:      noOps,
	}
	ctx := Context{Paths: testPaths()}
	detected := func() []tiers.Runtime { return []tiers.Runtime{tiers.Claude} }
	d := DefaultsFor(item, "", ctx, detected)
	if d.Saved != nil || !slices.Equal(d.Runtimes, []tiers.Runtime{tiers.Claude}) ||
		d.Settings["url"] != (SettingDefault{"https://d.example.com", "discovered"}) {
		t.Errorf("%+v", d)
	}
	UpsertEntry(&ctx.Config, config.Entry{Item: "svc", Runtimes: []tiers.Runtime{tiers.Codex},
		Settings: config.Settings{{Key: "url", Value: "https://s.example.com"}}})
	d = DefaultsFor(item, "", ctx, detected)
	if d.Saved == nil || !slices.Equal(d.Runtimes, []tiers.Runtime{tiers.Codex}) ||
		d.Settings["url"] != (SettingDefault{"https://s.example.com", "saved"}) {
		t.Errorf("%+v", d)
	}
	// Another scope has no saved entry.
	if d := DefaultsFor(item, "/r", ctx, detected); d.Saved != nil || d.Runtimes[0] != tiers.Claude {
		t.Errorf("%+v", d)
	}

	single := Item{ID: "one", Runtimes: []tiers.Runtime{tiers.Claude}, Ops: noOps}
	if d := DefaultsFor(single, "", Context{}, func() []tiers.Runtime { return []tiers.Runtime{tiers.Pi} }); !slices.Equal(d.Runtimes, []tiers.Runtime{tiers.Claude}) {
		t.Errorf("single: %v", d.Runtimes)
	}

	ladder := Context{Config: config.Config{Catalog: []config.Entry{
		{Item: config.LadderItem, Runtimes: []tiers.Runtime{tiers.Claude, tiers.Codex, tiers.Pi}},
	}}}
	plain := Item{ID: "plain", Ops: noOps}
	if d := DefaultsFor(plain, "", ladder, detected); !slices.Equal(d.Runtimes, []tiers.Runtime{tiers.Claude, tiers.Codex, tiers.Pi}) {
		t.Errorf("ladder: %v", d.Runtimes)
	}
	two := Item{ID: "two", Runtimes: []tiers.Runtime{tiers.Claude, tiers.Pi}, Ops: noOps}
	if d := DefaultsFor(two, "", ladder, detected); !slices.Equal(d.Runtimes, []tiers.Runtime{tiers.Claude, tiers.Pi}) {
		t.Errorf("filtered: %v", d.Runtimes)
	}
	if LadderRuntimes(config.Config{}) != nil {
		t.Error("LadderRuntimes without ladder")
	}
}

func TestForgetCatalog(t *testing.T) {
	mk := func() config.Config {
		return config.Config{Catalog: []config.Entry{
			{Item: "a", Runtimes: []tiers.Runtime{tiers.Claude, tiers.Codex}},
			{Item: "b", Runtimes: []tiers.Runtime{tiers.Claude}},
		}}
	}
	all := func(config.Entry) bool { return true }
	cfg := mk()
	ForgetCatalog(&cfg, all, []tiers.Runtime{tiers.Claude})
	if len(cfg.Catalog) != 1 || cfg.Catalog[0].Item != "a" || !slices.Equal(cfg.Catalog[0].Runtimes, []tiers.Runtime{tiers.Codex}) {
		t.Errorf("%+v", cfg.Catalog)
	}
	cfg = mk()
	orig := cfg.Catalog[0].Runtimes
	ForgetCatalog(&cfg, func(e config.Entry) bool { return e.Item == "a" }, []tiers.Runtime{tiers.Claude, tiers.Codex})
	if len(cfg.Catalog) != 1 || cfg.Catalog[0].Item != "b" || len(orig) != 2 {
		t.Errorf("%+v", cfg.Catalog)
	}
	cfg = mk()
	ForgetCatalog(&cfg, func(e config.Entry) bool { return e.Item == "a" }, nil)
	if len(cfg.Catalog) != 1 || cfg.Catalog[0].Item != "b" {
		t.Errorf("%+v", cfg.Catalog)
	}
}

func TestUpsertEntry(t *testing.T) {
	cfg := config.Config{Catalog: []config.Entry{{Item: "a"}, {Item: "b"}}}
	UpsertEntry(&cfg, config.Entry{Item: "a", Runtimes: []tiers.Runtime{tiers.Pi}})
	if len(cfg.Catalog) != 2 || cfg.Catalog[0].Item != "b" || cfg.Catalog[1].Item != "a" || len(cfg.Catalog[1].Runtimes) != 1 {
		t.Errorf("%+v", cfg.Catalog)
	}
}

func TestJSONGolden(t *testing.T) {
	for _, scenario := range []string{"kaneo-user-claude", "brief-project-claude"} {
		t.Run(scenario, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(goldenBase, scenario, "07-catalog-json", "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			root, errs := jsonc.Parse(string(raw), nil)
			if len(errs) > 0 {
				t.Fatal(errs)
			}
			list, _ := root.Get("items")
			str := func(v *jsonc.Value, k string) string {
				x, _ := v.Get(k)
				if x == nil {
					return ""
				}
				return x.Str
			}
			var items []Item
			var cfg config.Config
			counts := map[string]int{}
			var ids []string
			for _, it := range list.Items {
				items = append(items, Item{ID: str(it, "id"), Title: str(it, "title"), Description: str(it, "description")})
				ids = append(ids, str(it, "id"))
				entries, _ := it.Get("entries")
				for _, e := range entries.Items {
					entry := config.Entry{Item: str(e, "item"), Project: str(e, "project")}
					rts, _ := e.Get("runtimes")
					for _, r := range rts.Items {
						entry.Runtimes = append(entry.Runtimes, tiers.Runtime(r.Str))
					}
					st, _ := e.Get("settings")
					for _, m := range st.Members {
						entry.Settings = append(entry.Settings, config.Setting{Key: m.Key, Value: m.Value.Str})
					}
					n, _ := e.Get("files")
					var c int
					for _, ch := range n.Num {
						c = c*10 + int(ch-'0')
					}
					counts[EntryKey(entry.Item, entry.Project)] = c
					cfg.Catalog = append(cfg.Catalog, entry)
				}
			}
			if !slices.Equal(ids, order) {
				t.Errorf("golden ids %v != order", ids)
			}
			if len(cfg.Catalog) == 0 {
				t.Fatal("golden has no entries")
			}
			v := jsonFor(items, cfg, func(k string) int { return counts[k] })
			if got := jsonc.MarshalIndent(v, "  ") + "\n"; got != string(raw) {
				t.Errorf("catalog json differs:\n%s", got)
			}
		})
	}
}
