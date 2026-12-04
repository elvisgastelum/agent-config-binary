package kaneo_test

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
	"github.com/elvisgastelum/agent-config/internal/items/kaneo"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func contains(t *testing.T, name, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q", name, w)
		}
	}
}

func notContains(t *testing.T, name, text string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(text, n) {
			t.Errorf("%s has %q", name, n)
		}
	}
}

// jsonAt reads the value at pointer in a JSON file.
func jsonAt(t *testing.T, path string, pointer ...string) string {
	t.Helper()
	root, errs := jsonc.Parse(read(t, path), nil)
	if len(errs) > 0 {
		t.Fatalf("%s is not valid JSON", path)
	}
	v, ok := jsonc.GetAt(root, pointer)
	if !ok {
		return "<absent>"
	}
	return jsonc.Marshal(v)
}

func statusItems(t *testing.T, e *env) []string {
	t.Helper()
	entries, err := e.a.Status()
	if err != nil {
		t.Fatal(err)
	}
	var items []string
	for _, s := range entries {
		items = append(items, *s.Record.Item)
	}
	return items
}

func TestUserClaudeInstallsAndUninstalls(t *testing.T) {
	e := newEnv(t)
	cfg := cfgWith(kaneoEntry("", tiers.Claude))
	e.install(t, cfg, []string{key("")})
	h := e.home

	contains(t, "skill", read(t, filepath.Join(h, ".claude/skills/kaneo-work-tracking/SKILL.md")), "kaneo-scribe", "ladder-read-fast")
	scribe := read(t, filepath.Join(h, ".claude/agents/kaneo-scribe.md"))
	contains(t, "scribe", scribe, "## Team", "`ladder-designer-<rung>`", "model: claude-haiku-5-5", "mcp__kaneo__create_task")
	contains(t, "CLAUDE.md", read(t, filepath.Join(h, ".claude/CLAUDE.md")), "<!-- BEGIN agent-config:kaneo")
	if got := jsonAt(t, filepath.Join(h, ".claude.json"), "mcpServers", "kaneo"); got != `{"type":"http","url":"`+mcpURL+`"}` {
		t.Errorf("mcp server = %s", got)
	}
	items := statusItems(t, e)
	if len(items) != 4 || slices.ContainsFunc(items, func(i string) bool { return i != "kaneo@user" }) {
		t.Errorf("status items = %v", items)
	}

	if _, err := e.a.UninstallSelection(app.Selection{Key: "kaneo@user"}, false); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{".claude/skills/kaneo-work-tracking/SKILL.md", ".claude/agents/kaneo-scribe.md"} {
		if exists(filepath.Join(h, f)) {
			t.Errorf("%s still exists", f)
		}
	}
	if m := filepath.Join(h, ".claude/CLAUDE.md"); exists(m) {
		notContains(t, "CLAUDE.md", read(t, m), "agent-config:kaneo")
	}
	if j := filepath.Join(h, ".claude.json"); exists(j) {
		if got := jsonAt(t, j, "mcpServers", "kaneo"); got != "<absent>" {
			t.Errorf("mcp server left: %s", got)
		}
	}
	if items := statusItems(t, e); len(items) != 0 {
		t.Errorf("status after uninstall = %v", items)
	}
}

func TestLegacyBlockIsReplacedInPlace(t *testing.T) {
	e := newEnv(t)
	memory := filepath.Join(e.home, ".claude/CLAUDE.md")
	put(t, memory, "# Mine\n\n<!-- BEGIN kaneo-work-tracking-skill: managed by install.sh, edits inside this block are overwritten -->\nold\n<!-- END kaneo-work-tracking-skill -->\n")
	e.install(t, cfgWith(kaneoEntry("", tiers.Claude)), []string{key("")})
	text := read(t, memory)
	notContains(t, "CLAUDE.md", text, "kaneo-work-tracking-skill", "old\n")
	contains(t, "CLAUDE.md", text, "<!-- BEGIN agent-config:kaneo", "<!-- END agent-config:kaneo -->", "# Mine")
}

func TestKeepsOtherMCPServersAndRemovesOnlyKaneo(t *testing.T) {
	e := newEnv(t)
	j := filepath.Join(e.home, ".claude.json")
	put(t, j, `{"mcpServers":{"other":{"type":"stdio"}},"x":1}`)
	e.install(t, cfgWith(kaneoEntry("", tiers.Claude)), []string{key("")})
	if got := jsonAt(t, j, "x"); got != "1" {
		t.Errorf("x = %s", got)
	}
	if got := jsonAt(t, j, "mcpServers", "other"); got != `{"type":"stdio"}` {
		t.Errorf("other = %s", got)
	}
	if got := jsonAt(t, j, "mcpServers", "kaneo"); got != `{"type":"http","url":"`+mcpURL+`"}` {
		t.Errorf("kaneo = %s", got)
	}
	if _, err := e.a.UninstallSelection(app.Selection{Key: "kaneo@user"}, false); err != nil {
		t.Fatal(err)
	}
	if got := jsonAt(t, j, "x"); got != "1" {
		t.Errorf("x after = %s", got)
	}
	if got := jsonAt(t, j, "mcpServers", "other"); got != `{"type":"stdio"}` {
		t.Errorf("other after = %s", got)
	}
	if got := jsonAt(t, j, "mcpServers", "kaneo"); got != "<absent>" {
		t.Errorf("kaneo after = %s", got)
	}
}

func TestCodexBlockSkipsWhenTableExistsOutsideIt(t *testing.T) {
	e := newEnv(t)
	cfg := cfgWith(kaneoEntry("", tiers.Codex))
	e.install(t, cfg, []string{key("")})
	toml := filepath.Join(e.home, ".codex/config.toml")
	contains(t, "config.toml", read(t, toml), "# BEGIN agent-config:kaneo", "[mcp_servers.kaneo]", `url = "`+mcpURL+`"`)

	if _, err := e.a.UninstallSelection(app.Selection{Key: "kaneo@user"}, false); err != nil {
		t.Fatal(err)
	}
	const mine = "[mcp_servers.kaneo]\nurl = \"https://mine.example.com/api/mcp\"\n"
	put(t, toml, mine)
	plan, err := e.a.BuildPlan(cfg, []string{key("")})
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(plan.Ops, func(p ops.Planned) bool { return p.Op.Kind == manifest.KindBlock && p.Op.Path == toml })
	if i < 0 || plan.Ops[i].Action != ops.ActionSkip {
		t.Fatalf("toml op = %+v", plan.Ops)
	}
	if _, err := e.a.Apply(cfg, plan); err != nil {
		t.Fatal(err)
	}
	if got := read(t, toml); got != mine {
		t.Errorf("config.toml = %q", got)
	}
}

func TestProjectScopeAllRuntimes(t *testing.T) {
	e := newEnv(t)
	p := t.TempDir()
	cfg := cfgWith(kaneoEntry(p, tiers.Claude, tiers.OpenCode, tiers.Codex, tiers.Pi))
	e.install(t, cfg, []string{key(p)})
	files := []string{
		".claude/skills/kaneo-work-tracking/SKILL.md", ".opencode/skills/kaneo-work-tracking/SKILL.md",
		".agents/skills/kaneo-work-tracking/SKILL.md", ".pi/skills/kaneo-work-tracking/SKILL.md",
		".claude/agents/kaneo-scribe.md", ".opencode/agents/kaneo-scribe.md",
		".codex/agents/kaneo-scribe.toml", ".pi/agents/kaneo-scribe.md",
		".pi/mcp.json", ".mcp.json", "opencode.json", ".codex/config.toml", "CLAUDE.md", "AGENTS.md",
	}
	for _, f := range files {
		if !exists(filepath.Join(p, f)) {
			t.Errorf("%s missing", f)
		}
	}
	if got := jsonAt(t, filepath.Join(p, ".pi/mcp.json"), "mcpServers", "kaneo"); got != `{"url":"`+mcpURL+`"}` {
		t.Errorf("pi = %s", got)
	}
	if got := jsonAt(t, filepath.Join(p, ".mcp.json"), "mcpServers", "kaneo"); got != `{"type":"http","url":"`+mcpURL+`"}` {
		t.Errorf("claude = %s", got)
	}
	if got := jsonAt(t, filepath.Join(p, "opencode.json"), "mcp", "kaneo"); got != `{"enabled":true,"type":"remote","url":"`+mcpURL+`"}` {
		t.Errorf("opencode = %s", got)
	}
	contains(t, "config.toml", read(t, filepath.Join(p, ".codex/config.toml")), "[mcp_servers.kaneo]")
	agents := read(t, filepath.Join(p, "AGENTS.md"))
	if n := strings.Count(agents, "<!-- BEGIN agent-config:kaneo"); n != 1 {
		t.Errorf("AGENTS.md has %d kaneo blocks", n)
	}
	contains(t, "AGENTS.md", agents, "OpenCode:", "Codex:", "Pi:")
	notContains(t, "CLAUDE.md", read(t, filepath.Join(p, "CLAUDE.md")), "OpenCode:")
	for _, dir := range []string{".claude", ".config/opencode", ".codex", ".pi", ".agents", ".claude.json"} {
		if exists(filepath.Join(e.home, dir)) {
			t.Errorf("%s written to the home directory", dir)
		}
	}

	if _, err := e.a.UninstallSelection(app.Selection{Key: key(p)}, false); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if exists(filepath.Join(p, f)) {
			t.Errorf("%s survived the uninstall", f)
		}
	}
	if items := statusItems(t, e); len(items) != 0 {
		t.Errorf("status after uninstall = %v", items)
	}
}

func TestDroppedRuntimePlansRemoval(t *testing.T) {
	e := newEnv(t)
	cfg := cfgWith(kaneoEntry("", tiers.Claude, tiers.OpenCode))
	e.install(t, cfg, []string{key("")})
	skill := filepath.Join(e.home, ".config/opencode/skills/kaneo-work-tracking/SKILL.md")
	if !exists(skill) {
		t.Fatal("opencode skill missing")
	}
	cfg = cfgWith(kaneoEntry("", tiers.Claude))
	plan, err := e.a.BuildPlan(cfg, []string{"kaneo@user"})
	if err != nil {
		t.Fatal(err)
	}
	removed := 0
	for _, p := range plan.Ops {
		if p.Action == ops.ActionRemove {
			removed++
		}
		if (p.Op.Runtime == tiers.OpenCode) != (p.Action == ops.ActionRemove) {
			t.Errorf("op %s (%s) planned %s", p.Op.Label, p.Op.Runtime, p.Action)
		}
	}
	if removed == 0 {
		t.Error("no removals planned")
	}
	if _, err := e.a.Apply(cfg, plan); err != nil {
		t.Fatal(err)
	}
	if exists(skill) {
		t.Error("opencode skill survived")
	}
	if !exists(filepath.Join(e.home, ".claude/skills/kaneo-work-tracking/SKILL.md")) {
		t.Error("claude skill removed")
	}
}

func TestPiScribeHasToolAllowlistWithoutBash(t *testing.T) {
	e := newEnv(t)
	e.install(t, cfgWith(kaneoEntry("", tiers.Pi)), []string{key("")})
	scribe := read(t, filepath.Join(e.home, ".pi/agent/agents/kaneo-scribe.md"))
	contains(t, "scribe", scribe, "tools:", "  - tool_search")
	notContains(t, "scribe", scribe, "  - bash")
}

func TestPartialUninstallRestoresSharedBlock(t *testing.T) {
	e := newEnv(t)
	p := t.TempDir()
	cfg := cfgWith(kaneoEntry(p, tiers.OpenCode, tiers.Codex))
	e.install(t, cfg, []string{key(p)})

	out, err := e.a.UninstallSelection(app.Selection{Key: key(p), Runtimes: []tiers.Runtime{tiers.OpenCode}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RestoreErrors) != 0 {
		t.Fatalf("restore errors: %v", out.RestoreErrors)
	}
	agents := read(t, filepath.Join(p, "AGENTS.md"))
	contains(t, "AGENTS.md", agents, "<!-- BEGIN agent-config:kaneo", "a spawned sub-agent with `kaneo-scribe` as its role")
	notContains(t, "AGENTS.md", agents, "OpenCode:")
	saved, err := e.a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Catalog) != 1 || !slices.Equal(saved.Catalog[0].Runtimes, []tiers.Runtime{tiers.Codex}) {
		t.Errorf("saved catalog = %+v", saved.Catalog)
	}
}

func TestMissingProjectIsSkippedWithOneWarning(t *testing.T) {
	e := newEnv(t)
	p := filepath.Join(t.TempDir(), "gone")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := cfgWith(kaneoEntry(p, tiers.Claude))
	e.install(t, cfg, []string{key(p)})
	if err := os.RemoveAll(p); err != nil {
		t.Fatal(err)
	}
	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range plan.Ops {
		if strings.HasPrefix(o.Op.Path, p) {
			t.Errorf("op for the gone project: %+v", o)
		}
	}
	warnings := catalog.MissingProjectWarnings(cfg)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "is gone") {
		t.Errorf("warnings = %v", warnings)
	}
}

func TestModifiedFileIsKeptUntilForce(t *testing.T) {
	e := newEnv(t)
	cfg := cfgWith(kaneoEntry("", tiers.Claude))
	e.install(t, cfg, []string{key("")})
	skill := filepath.Join(e.home, ".claude/skills/kaneo-work-tracking/SKILL.md")
	put(t, skill, "edited\n")

	first, err := e.a.UninstallSelection(app.Selection{Key: "kaneo@user"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Kept()) == 0 {
		t.Error("no file kept")
	}
	if got := read(t, skill); got != "edited\n" {
		t.Errorf("skill = %q", got)
	}
	if !slices.Contains(loadedKeys(t, e), "kaneo@user") {
		t.Error("entry forgotten while a file was kept")
	}
	if _, err := e.a.UninstallSelection(app.Selection{Key: "kaneo@user"}, true); err != nil {
		t.Fatal(err)
	}
	if exists(skill) {
		t.Error("skill survived the forced uninstall")
	}
	if slices.Contains(loadedKeys(t, e), "kaneo@user") {
		t.Error("entry kept after the forced uninstall")
	}
}

func loadedKeys(t *testing.T, e *env) []string {
	t.Helper()
	cfg, err := e.a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, en := range cfg.Catalog {
		keys = append(keys, catalog.EntryKey(en.Item, en.Project))
	}
	return keys
}

func TestRestoreSharedReportsDirectoryInTheWay(t *testing.T) {
	e := newEnv(t)
	p := t.TempDir()
	cfg := cfgWith(kaneoEntry(p, tiers.OpenCode, tiers.Codex))
	e.install(t, cfg, []string{key(p)})
	agents := filepath.Join(p, "AGENTS.md")
	entries, err := e.a.Status()
	if err != nil {
		t.Fatal(err)
	}
	var owner tiers.Runtime
	for _, s := range entries {
		if s.Record.Path == agents {
			owner = s.Record.Runtime
		}
	}
	if owner == "" {
		t.Fatal("AGENTS.md has no record")
	}
	if _, err := e.a.UninstallSelection(app.Selection{Key: key(p), Runtimes: []tiers.Runtime{owner}}, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(agents); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	var remaining []tiers.Runtime
	for _, r := range []tiers.Runtime{tiers.OpenCode, tiers.Codex} {
		if r != owner {
			remaining = append(remaining, r)
		}
	}
	cfg = cfgWith(kaneoEntry(p, remaining...))
	errs, err := e.a.RestoreShared(cfg, []string{agents})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 {
		t.Errorf("restore errors = %v", errs)
	}
}

func TestNoURLPlansNoMCPOp(t *testing.T) {
	e := newEnv(t)
	entry := kaneoEntry("", tiers.Claude)
	entry.Settings = config.Settings{}
	plan, err := e.a.BuildPlan(cfgWith(entry), nil)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range plan.Ops {
		labels = append(labels, o.Op.Label)
	}
	want := []string{"kaneo skill kaneo-work-tracking", "kaneo agent kaneo-scribe (claude-haiku-5-5)", "kaneo instructions block"}
	if !slices.Equal(labels, want) {
		t.Errorf("labels = %q, want %q", labels, want)
	}
}

func TestOpLabelsAndOrder(t *testing.T) {
	e := newEnv(t)
	plan, err := e.a.BuildPlan(cfgWith(kaneoEntry("", tiers.Claude)), nil)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, o := range plan.Ops {
		labels = append(labels, o.Op.Label)
	}
	want := []string{"kaneo skill kaneo-work-tracking", "kaneo agent kaneo-scribe (claude-haiku-5-5)", "kaneo instructions block", "kaneo MCP server " + mcpURL}
	if !slices.Equal(labels, want) {
		t.Errorf("labels = %q, want %q", labels, want)
	}
}

func TestBaseURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://k.example.com/api/mcp/":                                  "https://k.example.com",
		"https://k.example.com/dashboard/workspace/abc/project/def?x=1#y": "https://k.example.com",
		"https://h.example.com/kaneo/dashboard":                           "https://h.example.com/kaneo",
		"https://k.example.com/api/mcp":                                   "https://k.example.com",
		"  https://K.example.com:443/ ":                                   "https://k.example.com",
		"http://localhost:1337/":                                          "http://localhost:1337",
		"ftp://x":                                                         "",
		"not a url":                                                       "",
		"":                                                                "",
		"https://":                                                        "",
		"https://k.example.com/a/../b/":                                   "https://k.example.com/b",
		"https://k.example.com:0443/":                                     "https://k.example.com",
		"https://k.example.com:8080/":                                     "https://k.example.com:8080",
		"https://k.example.com:65536/":                                    "",
		"https://k.example.com:80a/":                                      "",
		"http://127.1/":                                                   "http://127.0.0.1",
		"http://0x7f.0.0.1/":                                              "http://127.0.0.1",
		"http://127.0.0.256/":                                             "",
		"https:k.example.com":                                             "https://k.example.com",
		"https:/k.example.com":                                            "https://k.example.com",
		"https://k.example.com\\path":                                     "https://k.example.com/path",
		"https://k.example.com/a|b":                                       "https://k.example.com/a|b",
		"https://k.example.com/a b{c}":                                    "https://k.example.com/a%20b%7Bc%7D",
		"https://k.example.com/a^b":                                       "https://k.example.com/a%5Eb",
		"https://k.example.com/\x00":                                      "https://k.example.com",
		"https://[::ffff:1.2.3.4]":                                        "https://[::ffff:102:304]",
		"https://%a1":                                                     "",
		"https://1%bF":                                                    "",
		"https://.b%baF":                                                  "",
		"https://ａ.com":                                                   "",
		"https://bücher.example":                                          "",
	} {
		got, ok := kaneo.BaseURL(raw)
		if got != want || ok != (want != "") {
			t.Errorf("BaseURL(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
}

func TestBaseURLLoopbackShorthandHasNoWarning(t *testing.T) {
	base, ok := kaneo.BaseURL("http://127.1/")
	if !ok || kaneo.URLWarning(base) != "" {
		t.Errorf("BaseURL = %q, %v; warning %q", base, ok, kaneo.URLWarning(base))
	}
}

func TestDiscoverKeepsPartialTreeOnSyntaxError(t *testing.T) {
	e := newEnv(t)
	item, _ := catalog.Lookup("kaneo")
	put(t, filepath.Join(e.home, ".claude.json"), `{"mcpServers":{"kaneo":{"type":"http","url":"https://d.example.com/api/mcp"}} !`)
	got := item.Discover(e.a.Paths())
	if got["url"] != "https://d.example.com" {
		t.Errorf("Discover = %v", got)
	}
}

func TestURLWarning(t *testing.T) {
	if got := kaneo.URLWarning("http://k.example.com"); !strings.Contains(got, "not https") {
		t.Errorf("plain http: %q", got)
	}
	for _, ok := range []string{"http://localhost:1337", "http://127.0.0.1:80", "http://[::1]:8080", "https://k.example.com"} {
		if got := kaneo.URLWarning(ok); got != "" {
			t.Errorf("URLWarning(%q) = %q", ok, got)
		}
	}
}

func TestDefaultsDiscoverAndPreferSaved(t *testing.T) {
	e := newEnv(t)
	item, ok := catalog.Lookup("kaneo")
	if !ok {
		t.Fatal("kaneo not registered")
	}
	put(t, filepath.Join(e.home, ".claude.json"), `{"mcpServers":{"kaneo":{"type":"http","url":"https://d.example.com/api/mcp"}}}`)
	cfg := config.Default()
	ctx := catalog.Context{Config: cfg, Paths: e.a.Paths()}
	detected := func() []tiers.Runtime { return []tiers.Runtime{tiers.Claude} }
	found := catalog.DefaultsFor(item, "", ctx, detected)
	if !slices.Equal(found.Runtimes, []tiers.Runtime{tiers.Claude}) {
		t.Errorf("runtimes = %v", found.Runtimes)
	}
	if got := found.Settings["url"]; got != (catalog.SettingDefault{Value: "https://d.example.com", Source: "discovered"}) {
		t.Errorf("url = %+v", got)
	}

	saved := config.Entry{Item: "kaneo", Runtimes: []tiers.Runtime{tiers.Codex}, Settings: config.Settings{{Key: "url", Value: "https://s.example.com"}}}
	catalog.UpsertEntry(&cfg, saved)
	ctx.Config = cfg
	got := catalog.DefaultsFor(item, "", ctx, detected)
	if !slices.Equal(got.Runtimes, []tiers.Runtime{tiers.Codex}) {
		t.Errorf("saved runtimes = %v", got.Runtimes)
	}
	if want := (catalog.SettingDefault{Value: "https://s.example.com", Source: "saved"}); got.Settings["url"] != want {
		t.Errorf("saved url = %+v", got.Settings["url"])
	}
}

func TestSkillText(t *testing.T) {
	text := kaneo.SkillMarkdown(tiers.Claude, "m")
	section := strings.Split(text, "## Pull requests for ticket work")[1]
	lines := strings.Split(section, "\n")
	link := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "- Link every other ticket") })
	if link < 0 || !strings.HasPrefix(lines[link+1], "- Keep the PR title") {
		t.Error("the PR title rule does not follow the link rule")
	}
	notContains(t, "skill", text, "List workspace labels")
	contains(t, "skill", text, "create each label on the task with `create_label`", "a failed `create_label` is never retried")

	epic, _, _ := strings.Cut(strings.Split(text, "## Plan an epic")[1], "\n## ")
	contains(t, "epic section", epic, "titled `"+content.EpicTitlePrefix+"<outcome>`", "`epic`", "`Epic: <EPIC-ID>`", "`"+content.TouchesLine+" <", content.WaveRule)
	if !strings.HasSuffix(text, "unchanged.\n") || strings.HasSuffix(text, "\n\n") {
		t.Error("skill must end with one newline")
	}
}

func TestInstructionsBlockNamesSharingRuntimes(t *testing.T) {
	one := kaneo.InstructionsBlock([]tiers.Runtime{tiers.Claude})
	contains(t, "block", one, "through the Agent tool with `subagent_type: \"kaneo-scribe\"`, a cheap agent")
	many := kaneo.InstructionsBlock([]tiers.Runtime{tiers.OpenCode, tiers.Codex})
	contains(t, "block", many, "the `kaneo-scribe` agent (OpenCode: the task tool with the `kaneo-scribe` agent; Codex: a spawned sub-agent with `kaneo-scribe` as its role), a cheap agent")
}

func TestScribeBody(t *testing.T) {
	body := kaneo.ScribeBody()
	notContains(t, "scribe body", body, "and list workspace labels")
	contains(t, "scribe body", body,
		"Never call `list_workspace_labels`",
		"Never retry a create (task, label, relation, comment)",
		"- <unknown | skipped | error> | <call and its target> | <error>",
		"instead of the shape below",
		"For a write request, reply in exactly this shape:")
}

func TestToolsAreNamedAfterTheServer(t *testing.T) {
	tools := kaneo.Tools()
	if len(tools) != 24 || tools[0] != "mcp__kaneo__whoami" || tools[23] != "mcp__kaneo__list_workspace_members" {
		t.Errorf("tools = %v", tools)
	}
	tools[0] = "x"
	if kaneo.Tools()[0] != "mcp__kaneo__whoami" {
		t.Error("Tools shares its slice")
	}
	if kaneo.MCPURL("https://k") != "https://k/api/mcp" {
		t.Error("MCPURL")
	}
}
