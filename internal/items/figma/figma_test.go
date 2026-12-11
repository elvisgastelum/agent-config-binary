package figma_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/items/figma"
	"github.com/elvisgastelum/agent-config/internal/items/planning"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Ports of tests/figma.test.ts. Cases that exercise only the TypeScript CLI are listed at the
// end of the file as skipped. The TypeScript store tests execute the schema in SQLite; go.mod has
// no SQLite driver, so those ports assert on the schema text.

const section = figma.SectionHeading

var actionItems = []string{"continue", "brief", "planning"}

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

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func skillPath(root string) string {
	return filepath.Join(root, ".claude/skills", figma.FigmaItem, "SKILL.md")
}

func actionPath(root, name string) string {
	return filepath.Join(root, ".claude/skills", name, "SKILL.md")
}

// entry is a Claude entry of an item at a scope; settings are key, value pairs.
func entry(item, project string, settings ...string) config.Entry {
	e := config.Entry{Item: item, Project: project, Runtimes: []tiers.Runtime{tiers.Claude}, Settings: config.Settings{}}
	for i := 0; i+1 < len(settings); i += 2 {
		e.Settings.Set(settings[i], settings[i+1])
	}
	return e
}

func cfgOf(entries ...config.Entry) config.Config {
	c := config.Default()
	c.Catalog = entries
	return c
}

func actionEntries(project string) []config.Entry {
	var out []config.Entry
	for _, a := range actionItems {
		out = append(out, entry(a, project))
	}
	return out
}

// installOnly plans and applies cfg limited to the entries with these keys, and returns the
// items the plan touches.
func installOnly(t *testing.T, a *app.App, cfg config.Config, only ...string) []string {
	t.Helper()
	plan, err := a.BuildPlan(cfg, only)
	if err != nil {
		t.Fatal(err)
	}
	var items []string
	for _, o := range plan.Ops {
		// The Go CLI also plans the shared hook shim, which carries no scope.
		if strings.Contains(o.Op.Item, "@") && !slices.Contains(items, o.Op.Item) {
			items = append(items, o.Op.Item)
		}
	}
	res, err := a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
	return items
}

func actionKeys(project string) []string {
	var keys []string
	for _, a := range actionItems {
		keys = append(keys, catalog.EntryKey(a, project))
	}
	return keys
}

func figmaKey(project string) string { return catalog.EntryKey(figma.FigmaItem, project) }

func uninstall(t *testing.T, a *app.App, key string) {
	t.Helper()
	if _, err := a.UninstallSelection(app.Selection{Key: key}, false); err != nil {
		t.Fatal(err)
	}
}

func settingByKey(t *testing.T, key string) catalog.Setting {
	t.Helper()
	for _, s := range figma.Item().Settings {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("no setting %q", key)
	return catalog.Setting{}
}

// TS: install with no flags takes the default modes without asking
func TestInstallWithNoSettingsTakesDefaultModes(t *testing.T) {
	home := t.TempDir()
	a := newApp(home)
	installOnly(t, a, cfgOf(entry(figma.FigmaItem, "")), figmaKey(""))
	text := readFile(t, skillPath(home))
	contains(t, "skill", text,
		"name: "+figma.FigmaItem,
		"| design-led | `required` | yes |",
		"| frontend | `suggested` | no |",
		"| backend | `suggested` | no |",
		"| other | `off` | no |",
		"Design-led planning input",
		"4. For design-led work, show the frame list",
		"CREATE TABLE IF NOT EXISTS figma_requirements",
		"Design gap report:",
	)
}

// TS: flags set each track's mode and the human design review
func TestSettingsSetEachTrackModeAndHumanReview(t *testing.T) {
	// The flag values: trimmed and lower-cased against each setting's choices.
	if v, ok := settingByKey(t, "frontend").Normalize("Required"); !ok || v != "required" {
		t.Errorf("frontend Normalize(Required) = %q, %v", v, ok)
	}
	if v, ok := settingByKey(t, "backend").Normalize("off"); !ok || v != "off" {
		t.Errorf("backend Normalize(off) = %q, %v", v, ok)
	}
	if v, ok := settingByKey(t, figma.HumanReviewKey).Normalize("design-led,frontend"); !ok || v != "design-led,frontend" {
		t.Errorf("human-review Normalize = %q, %v", v, ok)
	}

	home := t.TempDir()
	a := newApp(home)
	cfg := cfgOf(entry(figma.FigmaItem, "", "frontend", "required", "backend", "off", figma.HumanReviewKey, "design-led,frontend"))
	installOnly(t, a, cfg, figmaKey(""))
	text := readFile(t, skillPath(home))
	contains(t, "skill", text, "| frontend | `required` | yes |", "| backend | `off` | no |")

	s := figma.Settings(cfg.Catalog[0].Settings)
	if !slices.Equal(s.HumanReview, []string{"design-led", "frontend"}) {
		t.Errorf("human review = %v", s.HumanReview)
	}

	// A re-install with the saved values changes nothing.
	installOnly(t, a, cfg, figmaKey(""))
	if got := readFile(t, skillPath(home)); got != text {
		t.Error("a re-install changed the skill")
	}
	contains(t, "skill", readFile(t, skillPath(home)), "| frontend | `required` | yes |")
}

// TS: a value outside a setting's choices is refused with the choices
func TestValueOutsideChoicesIsRefused(t *testing.T) {
	s := settingByKey(t, "frontend")
	if v, ok := s.Normalize("always"); ok {
		t.Errorf("Normalize(always) accepted as %q", v)
	}
	if want := []string{"required", "suggested", "off"}; !slices.Equal(s.Choices, want) {
		t.Errorf("choices = %v, want %v", s.Choices, want)
	}
	if got := catalog.SettingExample(s); got != "one of required, suggested, off" {
		t.Errorf("example = %q", got)
	}
}

// TS: installing the item re-renders the actions at its scope, and uninstalling restores them
func TestInstallRerendersActionsAndUninstallRestoresThem(t *testing.T) {
	home := t.TempDir()
	a := newApp(home)
	installOnly(t, a, cfgOf(actionEntries("")...), actionKeys("")...)
	plain := map[string]string{}
	for _, name := range actionItems {
		plain[name] = readFile(t, actionPath(home, name))
		notContains(t, name, plain[name], section)
	}

	cfg := cfgOf(append(actionEntries(""), entry(figma.FigmaItem, ""))...)
	items := installOnly(t, a, cfg, figmaKey(""))
	slices.Sort(items)
	if want := []string{"brief@user", "continue@user", figma.FigmaItem + "@user", "planning@user"}; !slices.Equal(items, want) {
		t.Errorf("plan items = %v, want %v", items, want)
	}

	for _, name := range actionItems {
		text := readFile(t, actionPath(home, name))
		if !strings.HasPrefix(text, strings.TrimRight(plain[name], " \t\r\n")) {
			t.Errorf("%s does not start with its plain text", name)
		}
		contains(t, name, text, section,
			"Load the `"+figma.FigmaItem+"` skill",
			"Modes here: design-led `required`, frontend `suggested`",
			"Figma is never changed")
	}
	contains(t, "planning", readFile(t, actionPath(home, "planning")), "the design tree gets a **Figma** branch")
	brief := readFile(t, actionPath(home, "brief"))
	contains(t, "brief", brief, "confirm nothing from Figma is missing", "the brief gets a `## Design` section after `## Gaps`")
	contains(t, "continue", readFile(t, actionPath(home, "continue")), "**After Review**: **Design check** (F5)")

	uninstall(t, a, figmaKey(""))
	if fileExists(skillPath(home)) {
		t.Error("the figma skill is still installed")
	}
	for _, name := range actionItems {
		if got := readFile(t, actionPath(home, name)); got != plain[name] {
			t.Errorf("%s is not restored: %s", name, firstDiff(got, plain[name]))
		}
	}
}

// TS: an action installed after the item gets its Figma lines, after its own text
func TestActionInstalledAfterItemGetsFigmaLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`on Windows the skill text embeds the absolute per-home briefs dir (backslash path), so the two temp homes differ in the text before the Figma section`)
	}
	plainHome := t.TempDir()
	plainApp := newApp(plainHome)
	installOnly(t, plainApp, cfgOf(actionEntries("")...), actionKeys("")...)

	home := t.TempDir()
	a := newApp(home)
	figmaEntry := entry(figma.FigmaItem, "")
	installOnly(t, a, cfgOf(figmaEntry), figmaKey(""))
	cfg := cfgOf(append([]config.Entry{figmaEntry}, actionEntries("")...)...)
	for _, name := range actionItems {
		plain := strings.TrimRight(readFile(t, actionPath(plainHome, name)), " \t\r\n")
		installOnly(t, a, cfg, catalog.EntryKey(name, ""))
		text := readFile(t, actionPath(home, name))
		i := strings.Index(text, section)
		if i <= 0 {
			t.Errorf("%s: section heading at index %d, want after its own text", name, i)
			continue
		}
		if got := strings.TrimRight(text[:i], " \t\r\n"); got != plain {
			t.Errorf("%s: text before the section is not its own text: %s", name, firstDiff(got, plain))
		}
	}
}

// TS: with every track off the actions render nothing
func TestEveryTrackOffRendersNothing(t *testing.T) {
	home := t.TempDir()
	a := newApp(home)
	installOnly(t, a, cfgOf(actionEntries("")...), actionKeys("")...)
	plain := map[string]string{}
	for _, name := range actionItems {
		plain[name] = readFile(t, actionPath(home, name))
	}
	off := entry(figma.FigmaItem, "", "design-led", "off", "frontend", "off", "backend", "off", "other", "off")
	installOnly(t, a, cfgOf(append(actionEntries(""), off)...), figmaKey(""))
	for _, name := range actionItems {
		if got := readFile(t, actionPath(home, name)); got != plain[name] {
			t.Errorf("%s changed with every track off: %s", name, firstDiff(got, plain[name]))
		}
	}
	contains(t, "skill", readFile(t, skillPath(home)), "| design-led | `off` | no |")
}

// TS: a track that is off gets no lines of its own
func TestOffTrackGetsNoLines(t *testing.T) {
	home := t.TempDir()
	a := newApp(home)
	installOnly(t, a, cfgOf(actionEntries("")...), actionKeys("")...)

	backendOff := entry(figma.FigmaItem, "", "backend", "off")
	installOnly(t, a, cfgOf(append(actionEntries(""), backendOff)...), figmaKey(""))
	brief := readFile(t, actionPath(home, "brief"))
	contains(t, "brief", brief,
		"`ladder-designer-balanced` for frontend and design-led tickets",
		"`design check (frontend, design-led)` → `ladder-designer-balanced`")
	notContains(t, "brief", brief, "design check (backend)", "for backend tickets")
	contains(t, "planning", readFile(t, actionPath(home, "planning")), "every frontend story that has none yet")
	skill := readFile(t, skillPath(home))
	notContains(t, "skill", skill, "**Backend**: derive what the UI needs", "- **backend**: `ladder-reviewer-balanced`")

	screensOff := entry(figma.FigmaItem, "", "backend", "suggested", "frontend", "off", "design-led", "off")
	installOnly(t, a, cfgOf(append(actionEntries(""), screensOff)...), figmaKey(""))
	// The brief's own routing table names the designer too, so look at its Figma lines only.
	brief = readFile(t, actionPath(home, "brief"))
	brief = brief[strings.Index(brief, section):]
	contains(t, "brief", brief, "`design check (backend)` → `ladder-reviewer-balanced`")
	notContains(t, "brief", brief, "ladder-designer-balanced")
	planningText := readFile(t, actionPath(home, "planning"))
	contains(t, "planning", planningText, "every backend story that has none yet")
	notContains(t, "planning", planningText, "For design-led work")
	offSkill := readFile(t, skillPath(home))
	contains(t, "skill", offSkill,
		"**Backend**: derive what the UI needs",
		"- **Minimum**: a frame, section or node. A whole-file link is refused")
	notContains(t, "skill", offSkill,
		"Design-led planning input", "design-led inventory", "For design-led work", "planning step 2 for design-led work")
}

// TS: a project-scope item leaves the user-scope actions alone
func TestProjectScopeItemLeavesUserActionsAlone(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	a := newApp(home)
	entries := append(actionEntries(""), actionEntries(project)...)
	installOnly(t, a, cfgOf(entries...), append(actionKeys(""), actionKeys(project)...)...)
	installOnly(t, a, cfgOf(append(entries, entry(figma.FigmaItem, project))...), figmaKey(project))
	notContains(t, "user brief", readFile(t, actionPath(home, "brief")), section)
	contains(t, "project brief", readFile(t, actionPath(project, "brief")), section)
	contains(t, "project skill", readFile(t, skillPath(project)), "name: "+figma.FigmaItem)
}

// TS: a user-scope item leaves a project's committed actions alone
func TestUserScopeItemLeavesProjectActionsAlone(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	a := newApp(home)
	entries := append(actionEntries(""), actionEntries(project)...)
	installOnly(t, a, cfgOf(entries...), append(actionKeys(""), actionKeys(project)...)...)
	installOnly(t, a, cfgOf(append(entries, entry(figma.FigmaItem, ""))...), figmaKey(""))
	contains(t, "user brief", readFile(t, actionPath(home, "brief")), section)
	for _, name := range actionItems {
		notContains(t, "project "+name, readFile(t, actionPath(project, name)), section)
	}
}

// tableSQL is the CREATE TABLE statement of a table in the schema.
func tableSQL(t *testing.T, name string) string {
	t.Helper()
	schema := figma.Schema()
	start := strings.Index(schema, "CREATE TABLE IF NOT EXISTS "+name+" (")
	if start < 0 {
		t.Fatalf("schema has no table %s", name)
	}
	end := strings.Index(schema[start:], "\n);")
	if end < 0 {
		t.Fatalf("table %s is not closed", name)
	}
	return schema[start : start+end]
}

// TS: a plan store with the Figma tables, as a run creates it (store() runs PLAN_SCHEMA, then
// FIGMA_SCHEMA twice)
func TestSchemaBuildsOnThePlanStoreAndRepeats(t *testing.T) {
	plan := planning.PlanSchema()
	for _, table := range []string{"tickets", "epics", "decisions"} {
		if !strings.Contains(plan, "CREATE TABLE IF NOT EXISTS "+table+" (") {
			t.Errorf("the plan schema lacks %s, which the figma tables reference", table)
		}
	}
	// Every statement is safe to repeat.
	for _, line := range strings.Split(figma.Schema(), "\n") {
		if strings.HasPrefix(line, "CREATE ") && !strings.HasPrefix(line, "CREATE TABLE IF NOT EXISTS ") && !strings.HasPrefix(line, "CREATE VIEW IF NOT EXISTS ") {
			t.Errorf("statement is not repeatable: %s", line)
		}
	}
	for _, table := range []string{"figma_tracks", "figma_designs", "figma_elements", "figma_states", "figma_requirements", "figma_trace", "figma_gates", "figma_gaps"} {
		tableSQL(t, table)
	}
	if figma.CoverageQuery != "SELECT * FROM figma_coverage;" {
		t.Errorf("coverage query = %q", figma.CoverageQuery)
	}
}

// TS: the coverage view lists everything still missing
func TestCoverageViewListsEverythingMissing(t *testing.T) {
	schema := figma.Schema()
	i := strings.Index(schema, "CREATE VIEW IF NOT EXISTS "+figma.CoverageView)
	if i < 0 {
		t.Fatal("no coverage view")
	}
	view := schema[i:]
	contains(t, "coverage view", view,
		"SELECT 'unconfirmed_design' AS problem, d.id AS item, d.name AS detail",
		"WHERE d.status = 'candidate'",
		"SELECT 'untraced_element', e.id, e.label",
		"SELECT 'untraced_requirement', r.id, r.statement",
		"WHERE r.origin = 'figma'",
		"SELECT 'missing_state', s.id || ':' || st.state, s.label",
		"SELECT 'empty' AS state UNION ALL SELECT 'loading' UNION ALL SELECT 'error' UNION ALL SELECT 'success'",
		"WHERE s.kind = 'screen' AND s.status = 'in_scope'")
}

// TS: the coverage view is empty once every element, requirement and state is accounted for
func TestCoverageViewEmptyWhenAccountedFor(t *testing.T) {
	schema := figma.Schema()
	view := schema[strings.Index(schema, "CREATE VIEW IF NOT EXISTS "+figma.CoverageView):]
	// Traced elements, traced requirements and states drop their rows; a stale design is its own row.
	contains(t, "coverage view", view,
		"AND NOT EXISTS (SELECT 1 FROM figma_trace t WHERE t.element_id = e.id)",
		"AND NOT EXISTS (SELECT 1 FROM figma_trace t WHERE t.requirement_id = r.id)",
		"AND NOT EXISTS (SELECT 1 FROM figma_states x WHERE x.screen_id = s.id AND x.state = st.state)",
		"SELECT 'stale_design', d.id, d.name FROM figma_designs d WHERE d.status = 'stale'")
	// An out of scope design is no longer a candidate, and a design with a reason is allowed.
	contains(t, "designs", tableSQL(t, "figma_designs"), "'candidate', 'in_scope', 'out_of_scope', 'stale', 'superseded'")
	contains(t, "states", tableSQL(t, "figma_states"), "'node', 'decision', 'not_applicable'")
}

// TS: elements of a design no longer in scope are not counted
func TestCoverageIgnoresElementsOfDesignsOutOfScope(t *testing.T) {
	schema := figma.Schema()
	view := schema[strings.Index(schema, "CREATE VIEW IF NOT EXISTS "+figma.CoverageView):]
	// Elements and screens only count through a design that is in scope or stale.
	if n := strings.Count(view, "d.status IN ('in_scope', 'stale')"); n != 2 {
		t.Errorf("the view filters designs by status %d times, want 2 (elements and screens)", n)
	}
	notContains(t, "coverage view", view, "superseded", "out_of_scope")
}

// TS: a planner redraft can delete its tickets and epics
func TestRedraftCanDeleteTicketsAndEpics(t *testing.T) {
	contains(t, "figma_requirements", tableSQL(t, "figma_requirements"), "ticket_id TEXT REFERENCES tickets(id) ON DELETE CASCADE")
	contains(t, "figma_trace", tableSQL(t, "figma_trace"), "requirement_id TEXT NOT NULL REFERENCES figma_requirements(id) ON DELETE CASCADE")
	gaps := tableSQL(t, "figma_gaps")
	contains(t, "figma_gaps", gaps,
		"ticket_id TEXT REFERENCES tickets(id) ON DELETE CASCADE",
		"epic_id TEXT REFERENCES epics(id) ON DELETE CASCADE")
	// The elements stay; a deferral to a deleted ticket is cleared.
	elements := tableSQL(t, "figma_elements")
	contains(t, "figma_elements", elements, "deferred_to TEXT REFERENCES tickets(id) ON DELETE SET NULL")
	notContains(t, "figma_elements", elements, "ON DELETE CASCADE")
}

// TS: the store refuses records the rules forbid
func TestStoreRefusesRecordsTheRulesForbid(t *testing.T) {
	// A waiver is always the user's.
	contains(t, "figma_gates", tableSQL(t, "figma_gates"),
		"CHECK (status <> 'waived' OR decided_by = 'user')",
		"decided_by TEXT CHECK (decided_by IN ('user', 'recommendation', 'check'))")
	// A requirement not in Figma names who decided it.
	contains(t, "figma_requirements", tableSQL(t, "figma_requirements"),
		"CHECK (origin = 'figma' OR decided_by IS NOT NULL)",
		"origin TEXT NOT NULL CHECK (origin IN ('figma', 'not_in_figma'))")
	// An element left out of scope gives its reason.
	contains(t, "figma_elements", tableSQL(t, "figma_elements"), "CHECK (status = 'in_scope' OR reason IS NOT NULL)")
}

// Skipped TS cases:
//
// - "figma flags apply only to installing the figma item": it checks the CLI's refusal of
//   --figma-frontend on another item and on uninstall; flag parsing is a stub until RIG-35.
// - "kaneo still needs its URL outside a terminal": it checks the CLI's --url handling, which
//   is a stub until RIG-35.
// - "an action installed after the item gets its Figma lines, before the T3 Code lines": only the
//   T3 ordering half is skipped; the t3-code-integration item is not ported yet, so there are no
//   T3 Code lines to order against.
// - "the README documents the item and its flags": the Go README does not document the figma
//   item yet.
