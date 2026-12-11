package loop

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type models struct{ Fast, Balanced, Deep string }

type golden struct {
	Constants       map[string]string `json:"constants"`
	StoreMigration  map[string]string `json:"storeMigration"`
	Phase           map[string]string `json:"phase"`
	StorePRLine     string            `json:"storePrLine"`
	StoreGlob       string            `json:"storeGlob"`
	SetStatus       string            `json:"setStatus"`
	SetEpicMerged   string            `json:"setEpicMerged"`
	PRDelivery      string            `json:"prDelivery"`
	EpicClosingStep []struct {
		Reviewer, Text string
	} `json:"epicClosingStep"`
	TicketPhases []struct {
		Branch, Review string
		Phases         []string
	} `json:"ticketPhases"`
	ModelRouting []struct {
		Runtime tiers.Runtime
		Models  models
		Review  string
		Text    string
	} `json:"modelRouting"`
	StoreAccess []struct {
		Scribe  string
		Runtime *tiers.Runtime
		Text    string
	} `json:"storeAccess"`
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
	raw, err := os.ReadFile("testdata/loop.json")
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
	g := loadGolden(t)
	want := map[string]string{
		"AWAITING_HUMAN_MERGE":       AwaitingHumanMerge,
		"BASE_PLACEHOLDER":           BasePlaceholder,
		"EPIC_BASE_RESOLVE":          EpicBaseResolve,
		"EPIC_BASE_RULE":             EpicBaseRule,
		"EPIC_BRANCH_CREATE":         EpicBranchCreate,
		"EPIC_BRANCH_LINE":           EpicBranchLine,
		"EPIC_BRANCH_MERGE_OVERRIDE": EpicBranchMergeOverride,
		"EPIC_BRANCH_PLACEHOLDER":    EpicBranchPlaceholder,
		"EPIC_MERGE_RULE":            EpicMergeRule,
		"EPIC_PR_COMMENT":            EpicPRComment,
		"EPIC_PR_URL_PLACEHOLDER":    EpicPRURLPlaceholder,
		"KANEO_PR_LINE":              KaneoPRLine,
		"NO_EPIC_BRANCH":             NoEpicBranch,
		"PHASE_PREFIX":               PhasePrefix,
		"ROUTED_REVIEW":              RoutedReview,
		"EPIC_MERGED_AT_COLUMN":      EpicMergedAtColumn,
		"EPIC_PR_URL_COLUMN":         EpicPRURLColumn,
		"MONTH_ORDER_EXAMPLE":        MonthOrderExample,
		"PR_URL_COLUMN":              PRURLColumn,
		"SESSIONS_TABLE":             SessionsTable,
		"START_SESSION":              StartSession,
		"STORE_HEADING":              StoreHeading,
		"WRITTEN_STATUS":             WrittenStatus,
		"PLANS_DIR":                  content.PlansDir,
		"PLAN_DB":                    content.PlanDB,
		"STORE_WRITE_PREFIX":         content.StoreWritePrefix,
		"PYTHON_FALLBACK":            content.PythonFallback,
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

func TestGoldenTexts(t *testing.T) {
	g := loadGolden(t)
	m := StoreMigration
	for key, got := range map[string]string{
		"check": m.Check, "addPrUrl": m.AddPRURL, "epicsCheck": m.EpicsCheck,
		"addEpicPrUrl": m.AddEpicPRURL, "epicsMergedCheck": m.EpicsMergedCheck,
		"addEpicMergedAt": m.AddEpicMergedAt, "sessions": m.Sessions,
	} {
		w, ok := g.StoreMigration[key]
		if !ok {
			t.Errorf("storeMigration lacks %s", key)
		}
		eq(t, "storeMigration."+key, got, w)
	}
	if len(g.StoreMigration) != 7 {
		t.Errorf("storeMigration has %d keys, want 7", len(g.StoreMigration))
	}
	if len(g.Phase) != 6 {
		t.Fatalf("phase has %d entries in fixture, want 6", len(g.Phase))
	}
	for name, w := range g.Phase {
		eq(t, "phase "+name, Phase(name), w)
	}
	eq(t, "storePrLine", StorePRLine(), g.StorePRLine)
	eq(t, "storeGlob", StoreGlob(), g.StoreGlob)
	eq(t, "setStatus", SetStatus("in-progress"), g.SetStatus)
	eq(t, "setEpicMerged", SetEpicMerged(), g.SetEpicMerged)
	eq(t, "prDelivery", PRDelivery(), g.PRDelivery)
	if len(g.EpicClosingStep) != 2 {
		t.Fatalf("epicClosingStep has %d entries in fixture, want 2", len(g.EpicClosingStep))
	}
	for _, c := range g.EpicClosingStep {
		eq(t, "epicClosingStep "+c.Reviewer, EpicClosingStep(c.Reviewer), c.Text)
	}
	if len(g.TicketPhases) != 4 {
		t.Fatalf("ticketPhases has %d entries in fixture, want 4", len(g.TicketPhases))
	}
	for _, c := range g.TicketPhases {
		name := fmt.Sprintf("ticketPhases(%s, %s)", c.Branch, c.Review)
		got := TicketPhases(c.Branch, c.Review)
		if len(got) != len(c.Phases) {
			t.Errorf("%s: got %d items, want %d", name, len(got), len(c.Phases))
			continue
		}
		for i := range got {
			eq(t, fmt.Sprintf("%s[%d]", name, i), got[i], c.Phases[i])
		}
	}
	if len(g.ModelRouting) != 16 {
		t.Fatalf("modelRouting has %d entries in fixture, want 16", len(g.ModelRouting))
	}
	seen := map[tiers.Runtime]bool{}
	perRuntime := map[tiers.Runtime]int{}
	for _, c := range g.ModelRouting {
		seen[c.Runtime] = true
		perRuntime[c.Runtime]++
		ms := content.Models{Fast: c.Models.Fast, Balanced: c.Models.Balanced, Deep: c.Models.Deep}
		eq(t, fmt.Sprintf("modelRouting(%s, %s, %s)", c.Runtime, c.Models.Fast, c.Review),
			ModelRouting(c.Runtime, ms, c.Review), c.Text)
	}
	for _, r := range tiers.Runtimes {
		if !seen[r] {
			t.Errorf("modelRouting fixture lacks runtime %s", r)
		}
		if perRuntime[r] != 4 {
			t.Fatalf("modelRouting has %d entries for runtime %s in fixture, want 4", perRuntime[r], r)
		}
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

func TestGoldenStoreAccess(t *testing.T) {
	g := loadGolden(t)
	if len(g.StoreAccess) != 5 {
		t.Fatalf("storeAccess has %d entries in fixture, want 5", len(g.StoreAccess))
	}
	seen := map[tiers.Runtime]bool{}
	for _, c := range g.StoreAccess {
		name := "storeAccess(" + c.Scribe + ")"
		eq(t, name, tsText(StoreAccess(c.Scribe)), c.Text)
		if c.Runtime != nil {
			seen[*c.Runtime] = true
			eq(t, name+" scribe", c.Scribe, content.Call(*c.Runtime, content.Scribe))
		}
	}
	for _, r := range tiers.Runtimes {
		if !seen[r] {
			t.Errorf("storeAccess fixture lacks runtime %s", r)
		}
	}
	if len(seen) != len(tiers.Runtimes) {
		t.Errorf("fixture covers %d runtimes, Go has %d", len(seen), len(tiers.Runtimes))
	}
}

func TestOutputs(t *testing.T) {
	outs := Outputs()
	if err := content.CheckOutputs("loop", outs); err != nil {
		t.Fatal(err)
	}
	if len(outs) != 5 {
		t.Errorf("got %d outputs, want 5", len(outs))
	}
	for name, text := range map[string]string{
		"prDelivery": PRDelivery(), "epicClosingStep": EpicClosingStep("r"),
		"ticketPhases": strings.Join(TicketPhases("main", "r"), "\n"),
		"modelRouting": ModelRouting(tiers.Claude, content.Models{}, "r"), "storeAccess": StoreAccess("s"),
	} {
		if text == "" || strings.HasSuffix(text, "\n") {
			t.Errorf("%s: empty or trailing newline", name)
		}
	}
}
