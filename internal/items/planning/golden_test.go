package planning

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type models struct{ Fast, Balanced, Deep string }

type golden struct {
	Home      string            `json:"home"`
	Project   string            `json:"project"`
	Constants map[string]string `json:"constants"`
	Item      struct {
		ID, Title, Description string
		Settings               int
	} `json:"item"`
	PlanKinds map[string]struct {
		FanOut int
		Start  tiers.Tier
	} `json:"planKinds"`
	DraftStatus   map[string]string                   `json:"draftStatus"`
	ReviewVerdict map[string]string                   `json:"reviewVerdict"`
	StopLines     map[tiers.Runtime]map[string]string `json:"stopLines"`
	ActionCommand []struct {
		Runtime tiers.Runtime
		Name    string
		Text    string
	} `json:"actionCommand"`
	ActionFrontmatter []struct {
		Runtime tiers.Runtime
		Text    string
	} `json:"actionFrontmatter"`
	CodexPolicy string `json:"codexPolicy"`
	PlannerName []struct {
		Tier tiers.Tier
		Text string
	} `json:"plannerName"`
	PlannerBody []struct {
		Tier tiers.Tier
		Text string
	} `json:"plannerBody"`
	PlannerDescription []struct {
		Tier  tiers.Tier
		Model string
		Text  string
	} `json:"plannerDescription"`
	// Templates is the skill text per runtime, with sentinels where the models go.
	Templates        map[tiers.Runtime]string `json:"templates"`
	PlanningMarkdown []struct {
		Runtime tiers.Runtime
		Models  models
	} `json:"planningMarkdown"`
	// Contents holds every literal op text once; an op content points into it.
	Contents []string   `json:"contents"`
	Ops      []goldenOp `json:"ops"`
}

// expandTemplate puts the models into a skill text template.
func expandTemplate(tpl string, m models) string {
	return strings.NewReplacer("@@FAST@@", m.Fast, "@@BALANCED@@", m.Balanced, "@@DEEP@@", m.Deep).Replace(tpl)
}

// opContent resolves an op's content: an index into contents, or a list of parts, each an
// index, a template expansion {tpl, models} or a planner body {body}.
func (g golden) opContent(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var index int
	if json.Unmarshal(raw, &index) == nil {
		return g.Contents[index]
	}
	var parts []json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		t.Fatalf("op content %s: %v", raw, err)
	}
	var sb strings.Builder
	for _, p := range parts {
		var i int
		if json.Unmarshal(p, &i) == nil {
			sb.WriteString(g.Contents[i])
			continue
		}
		var part struct {
			Tpl    tiers.Runtime
			Models models
			Body   tiers.Tier
		}
		if err := json.Unmarshal(p, &part); err != nil {
			t.Fatalf("op content part %s: %v", p, err)
		}
		if part.Body != "" {
			sb.WriteString(PlannerBody(part.Body))
		} else {
			sb.WriteString(expandTemplate(g.Templates[part.Tpl], part.Models))
		}
	}
	return sb.String()
}

type goldenOp struct {
	Runtime tiers.Runtime
	TierSet string
	Project string
	Kind    manifest.Kind
	Path    string
	Label   string
	Content json.RawMessage
	Markers [][2]string
	Event   string
	Matcher string
}

// firstDiff reports the first differing byte offset with context from both texts.
func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	ctx := func(s string) string {
		lo, hi := max(i-30, 0), min(i+30, len(s))
		if lo > len(s) {
			lo = len(s)
		}
		return s[lo:hi]
	}
	return fmt.Sprintf("first difference at byte %d (got %d bytes, want %d):\n  golden: %q\n  go:     %q", i, len(got), len(want), ctx(want), ctx(got))
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	raw, err := os.ReadFile("testdata/planning.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func eq(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %s", name, firstDiff(got, want))
	}
}

func TestGoldenConstants(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`hook matcher gains PowerShell on Windows (intended Windows difference from the TypeScript golden)`)
	}
	g := loadGolden(t)
	want := map[string]string{
		"DRAFT_PHASE":                 DraftPhase,
		"GAP_LABEL":                   GapLabel,
		"GAP_TITLE_PREFIX":            GapTitlePrefix,
		"NOT_AUTHORIZATION_SENTENCE":  NotAuthorizationSentence,
		"PLANNER_PREFIX":              PlannerPrefix,
		"PLANNING":                    Planning,
		"PLANNING_BLOCK_HEADING":      PlanningBlockHeading,
		"PLANNING_GUARD_MATCHER":      PlanningGuardMatcher,
		"PLANNING_GUARD_NAME":         PlanningGuardName,
		"PLANNING_HINT":               PlanningHint,
		"PLANNING_INSTRUCTIONS_BLOCK": PlanningInstructionsBlock,
		"PLANS_DIR":                   content.PlansDir,
		"PLAN_DB":                     content.PlanDB,
		"PLAN_SCHEMA":                 PlanSchema(),
		"PLAN_STORE_PATH":             PlanStorePath,
		"PYTHON_FALLBACK":             content.PythonFallback,
		"READ_ONLY_SENTENCE":          ReadOnlySentence,
		"STORE_PATH_RULE":             StorePathRule,
		"STORE_WRITE_PREFIX":          content.StoreWritePrefix,
	}
	if len(g.Constants) != len(want) {
		t.Errorf("fixture has %d constants, test maps %d", len(g.Constants), len(want))
	}
	for key, w := range g.Constants {
		got, ok := want[key]
		if !ok {
			t.Errorf("constant %s has no Go counterpart", key)
			continue
		}
		eq(t, key, got, w)
	}
}

func TestGoldenKindsAndReplies(t *testing.T) {
	g := loadGolden(t)
	if len(g.PlanKinds) != len(PlanKinds) {
		t.Fatalf("fixture has %d plan kinds, Go has %d", len(g.PlanKinds), len(PlanKinds))
	}
	for _, k := range PlanKinds {
		w, ok := g.PlanKinds[k.Name]
		if !ok {
			t.Errorf("plan kind %s is not in the fixture", k.Name)
			continue
		}
		if k.FanOut != w.FanOut || k.Start != w.Start {
			t.Errorf("plan kind %s = %d/%s, want %d/%s", k.Name, k.FanOut, k.Start, w.FanOut, w.Start)
		}
	}
	eq(t, "draftStatus.done", DraftStatusDone, g.DraftStatus["done"])
	eq(t, "draftStatus.escalate", DraftStatusEscalate, g.DraftStatus["escalate"])
	eq(t, "reviewVerdict.pass", ReviewVerdictPass, g.ReviewVerdict["pass"])
	eq(t, "reviewVerdict.revise", ReviewVerdictRevise, g.ReviewVerdict["revise"])
	if len(g.DraftStatus) != 2 || len(g.ReviewVerdict) != 2 {
		t.Errorf("fixture has %d draft statuses and %d verdicts, want 2 and 2", len(g.DraftStatus), len(g.ReviewVerdict))
	}
	if len(g.StopLines) != len(tiers.Runtimes) {
		t.Fatalf("stopLines covers %d runtimes in fixture, want %d", len(g.StopLines), len(tiers.Runtimes))
	}
	for _, r := range tiers.Runtimes {
		w, s := g.StopLines[r], StopLines(r)
		if len(w) != 4 {
			t.Errorf("stopLines(%s) has %d keys in fixture, want 4", r, len(w))
		}
		eq(t, "stopLines("+string(r)+").both", s.Both, w["both"])
		eq(t, "stopLines("+string(r)+").brief", s.Brief, w["brief"])
		eq(t, "stopLines("+string(r)+").continue", s.Continue, w["continue"])
		eq(t, "stopLines("+string(r)+").none", s.None, w["none"])
	}
}

func TestGoldenHelpers(t *testing.T) {
	g := loadGolden(t)
	if len(g.ActionCommand) != len(tiers.Runtimes) || len(g.ActionFrontmatter) != len(tiers.Runtimes) {
		t.Fatalf("fixture has %d commands and %d frontmatters, want %d each", len(g.ActionCommand), len(g.ActionFrontmatter), len(tiers.Runtimes))
	}
	for _, c := range g.ActionCommand {
		eq(t, "actionCommand("+string(c.Runtime)+")", actionCommand(c.Runtime, c.Name), c.Text)
	}
	for _, c := range g.ActionFrontmatter {
		got := actionFrontmatter(c.Runtime, "planning", `A <summary> & "more".`, "[a | b] <what>")
		eq(t, "actionFrontmatter("+string(c.Runtime)+")", got, c.Text)
	}
	eq(t, "CODEX_POLICY", codexPolicy, g.CodexPolicy)
	if len(g.PlannerName) != len(tiers.Tiers) {
		t.Fatalf("plannerName has %d entries in fixture, want %d", len(g.PlannerName), len(tiers.Tiers))
	}
	for _, c := range g.PlannerName {
		eq(t, "plannerName("+string(c.Tier)+")", PlannerName(c.Tier), c.Text)
	}
	if len(g.PlannerDescription) != 6 {
		t.Fatalf("plannerDescription has %d entries in fixture, want 6", len(g.PlannerDescription))
	}
	for _, c := range g.PlannerDescription {
		eq(t, fmt.Sprintf("plannerDescription(%s, %q)", c.Tier, c.Model), PlannerDescription(c.Tier, c.Model), c.Text)
	}
}

// tsText turns the Windows-only Git for Windows paragraph back into the TypeScript text, so
// the rest of the produced text is still compared with the golden on Windows.
func tsText(s string) string {
	if runtime.GOOS == "windows" {
		return strings.ReplaceAll(s, content.PythonFallbackWindows, content.PythonFallback)
	}
	return s
}

func TestGoldenTexts(t *testing.T) {
	g := loadGolden(t)
	if len(g.PlannerBody) != len(tiers.Tiers) {
		t.Fatalf("plannerBody has %d entries in fixture, want %d", len(g.PlannerBody), len(tiers.Tiers))
	}
	for _, c := range g.PlannerBody {
		eq(t, "plannerBody("+string(c.Tier)+")", tsText(PlannerBody(c.Tier)), c.Text)
	}
	if len(g.PlanningMarkdown) != 8 {
		t.Fatalf("planningMarkdown has %d entries in fixture, want 8", len(g.PlanningMarkdown))
	}
	perRuntime := map[tiers.Runtime]int{}
	for _, c := range g.PlanningMarkdown {
		perRuntime[c.Runtime]++
		ms := content.Models{Fast: c.Models.Fast, Balanced: c.Models.Balanced, Deep: c.Models.Deep}
		eq(t, fmt.Sprintf("planningMarkdown(%s, %s)", c.Runtime, c.Models.Fast), tsText(PlanningMarkdown(c.Runtime, ms)), expandTemplate(g.Templates[c.Runtime], c.Models))
	}
	for _, r := range tiers.Runtimes {
		if perRuntime[r] != 2 {
			t.Errorf("planningMarkdown has %d entries for runtime %s in fixture, want 2", perRuntime[r], r)
		}
	}
}

// TestPlanSchemaSessions checks the schema embeds the same sessions table the loop's migration uses.
func TestPlanSchemaSessions(t *testing.T) {
	if !strings.Contains(PlanSchema(), "\n"+loop.StoreMigration.Sessions+"\n") {
		t.Error("PlanSchema lacks the loop's sessions schema")
	}
}

func fixtureContext(t *testing.T, g golden, tierSet string) catalog.Context {
	t.Helper()
	home := g.Home
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	cfg := config.Default()
	if tierSet == "custom" {
		for _, r := range tiers.Runtimes {
			cfg.Tiers[r] = tiers.TierMap{
				tiers.Fast:     {Model: "m-fast", Effort: tiers.EffortLow},
				tiers.Balanced: {Model: "m-balanced", Effort: tiers.EffortMedium},
				tiers.Deep:     {Model: "", Effort: tiers.EffortHigh},
			}
		}
	}
	return catalog.Context{Config: cfg, Paths: p}
}

func TestGoldenOps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`op paths are built with filepath.Join (backslashes) against forward-slash golden paths, and skill text gains the Git for Windows paragraph`)
	}
	g := loadGolden(t)
	if len(g.Ops) != 88 {
		t.Fatalf("fixture has %d ops, want 88", len(g.Ops))
	}
	type key struct {
		runtime tiers.Runtime
		tierSet string
		project string
	}
	want := map[key][]goldenOp{}
	for _, o := range g.Ops {
		k := key{o.Runtime, o.TierSet, o.Project}
		want[k] = append(want[k], o)
	}
	if len(want) != 16 {
		t.Fatalf("fixture has %d op groups, want 16", len(want))
	}
	item := Item()
	for k, wantOps := range want {
		name := fmt.Sprintf("%s/%s/%q", k.runtime, k.tierSet, k.project)
		ctx := fixtureContext(t, g, k.tierSet)
		entry := config.Entry{Item: Planning, Project: k.project, Runtimes: []tiers.Runtime{k.runtime}}
		got := item.Ops(ctx, entry, k.runtime)
		if len(got) != len(wantOps) {
			t.Errorf("%s: got %d ops, want %d", name, len(got), len(wantOps))
			continue
		}
		for i, w := range wantOps {
			op := got[i]
			at := fmt.Sprintf("%s[%d] %s", name, i, w.Label)
			if op.Kind != w.Kind || op.Runtime != k.runtime || op.Component != "catalog" {
				t.Errorf("%s: kind/runtime/component = %s/%s/%s, want %s/%s/catalog", at, op.Kind, op.Runtime, op.Component, w.Kind, k.runtime)
			}
			eq(t, at+" path", op.Path, w.Path)
			eq(t, at+" label", op.Label, w.Label)
			eq(t, at+" content", op.Content, g.opContent(t, w.Content))
			if len(op.Markers) != len(w.Markers) {
				t.Errorf("%s: %d markers, want %d", at, len(op.Markers), len(w.Markers))
			} else {
				for j := range w.Markers {
					if op.Markers[j] != w.Markers[j] {
						t.Errorf("%s: markers[%d] = %v, want %v", at, j, op.Markers[j], w.Markers[j])
					}
				}
			}
			eq(t, at+" event", op.Event, w.Event)
			eq(t, at+" matcher", op.Matcher, w.Matcher)
			if w.Kind == manifest.KindJSONHook {
				scope := hookcmd.ScopeUser
				if k.project != "" {
					scope = hookcmd.ScopeProject
				}
				eq(t, at+" command", op.Command, hookcmd.Command(ctx.Paths, scope))
				eq(t, at+" args", strings.Join(op.Args, " "), "hook "+PlanningGuardName)
				eq(t, at+" onFailure", op.OnFailure, "block")
			}
		}
	}
}

func TestItem(t *testing.T) {
	g := loadGolden(t)
	it := Item()
	eq(t, "id", it.ID, g.Item.ID)
	eq(t, "title", it.Title, g.Item.Title)
	eq(t, "description", it.Description, g.Item.Description)
	if len(it.Settings) != g.Item.Settings || it.UserOnly || it.Runtimes != nil {
		t.Errorf("item has %d settings, userOnly %v, runtimes %v", len(it.Settings), it.UserOnly, it.Runtimes)
	}
	if it.Discover == nil || len(it.Discover(paths.Paths{})) != 0 {
		t.Error("discover should return nothing")
	}
	if it.Ops == nil {
		t.Error("item has no Ops")
	}
	for _, r := range tiers.Runtimes {
		if !it.Supports(r) {
			t.Errorf("item does not support %s", r)
		}
	}
}

func TestOutputs(t *testing.T) {
	outs := Outputs()
	if err := content.CheckOutputs("planning", outs); err != nil {
		t.Fatal(err)
	}
	if len(outs) != 3 {
		t.Errorf("got %d outputs, want 3", len(outs))
	}
	for name, text := range map[string]string{
		"planningMarkdown": PlanningMarkdown(tiers.Claude, content.Models{}),
		"plannerBody":      PlannerBody(tiers.Fast), "planSchema": PlanSchema(),
	} {
		if strings.TrimSpace(text) == "" || strings.Contains(text, "<no value>") || strings.Contains(text, "{{") {
			t.Errorf("%s: empty or unrendered", name)
		}
	}
}
