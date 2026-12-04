package loop

import (
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

var testModels = content.Models{Fast: "fast-model", Balanced: "balanced-model", Deep: "deep-model"}

func contains(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("text lacks %q", want)
	}
}

func lineWith(t *testing.T, text, part string) string {
	t.Helper()
	for _, l := range strings.Split(text, "\n") {
		if strings.Contains(l, part) {
			return l
		}
	}
	t.Fatalf("no line contains %q", part)
	return ""
}

func TestModelRouting(t *testing.T) {
	table := ModelRouting(tiers.Claude, testModels, RoutedReview)
	contains(t, table, "| Store reads and writes | the session or orchestrator working the ticket, at the absolute store path it was given; every write starts with `"+content.StoreWritePrefix+"` |")
	if content.StoreWritePrefix != "PRAGMA busy_timeout = 5000; PRAGMA foreign_keys = ON;" {
		t.Errorf("write prefix is %q", content.StoreWritePrefix)
	}
	if strings.Contains(table, ".timeout") {
		t.Error("table mentions .timeout")
	}
	contains(t, table, "| Kaneo reads and writes | `kaneo-scribe` (fast-model) |")
	for _, r := range tiers.Runtimes {
		contains(t, ModelRouting(r, testModels, RoutedReview), "| Store reads and writes |")
	}
}

func TestRoutedReview(t *testing.T) {
	want := "none and low risk: `" + tiers.AgentName(tiers.RoleReview, tiers.Balanced) +
		"`; medium and high: `" + tiers.AgentName(tiers.RoleReview, tiers.Deep) + "`"
	if RoutedReview != want {
		t.Errorf("RoutedReview = %q, want %q", RoutedReview, want)
	}
}

func TestPRDelivery(t *testing.T) {
	text := PRDelivery()
	if got := StorePRLine(); got != "Plan: <ID> — <title> (.plans/<MM-yyyy>/<slug>/plan.sqlite)" {
		t.Errorf("StorePRLine = %q", got)
	}
	store := lineWith(t, text, "store ticket")
	contains(t, store, "starts with `"+StorePRLine()+"`")
	contains(t, store, "and has no Kaneo link line")
	if strings.Contains(store, "Kaneo: [") {
		t.Error("store line has the Kaneo link line")
	}
	contains(t, text, "the session or orchestrator that opened it writes the PR URL to `tickets.pr_url` and sets `ended_at` on its `ticket_sessions` row")
	if KaneoPRLine != "Kaneo: [<IDENTIFIER> — <ticket title>](<ticket URL>)" {
		t.Errorf("KaneoPRLine = %q", KaneoPRLine)
	}
	contains(t, lineWith(t, text, "Kaneo ticket"), "starts with `"+KaneoPRLine+"`")
}

func TestEpicConstants(t *testing.T) {
	if EpicBranchLine != "Epic branch:" {
		t.Errorf("EpicBranchLine = %q", EpicBranchLine)
	}
	if EpicBaseRule != "`dev` when `origin/dev` exists, else the default branch" {
		t.Errorf("EpicBaseRule = %q", EpicBaseRule)
	}
	if EpicPRComment != "Epic PR:" {
		t.Errorf("EpicPRComment = %q", EpicPRComment)
	}
	contains(t, EpicMergeRule, "merges the epic PR only after the user approves it in the chat")
	contains(t, EpicMergeRule, "`awaiting human merge`")
}

func TestEpicClosingStep(t *testing.T) {
	step := EpicClosingStep("`ladder-reviewer-deep`")
	for _, want := range []string{
		"over `origin/<base>...origin/<epic-branch>`",
		"open one PR `<epic-branch>` -> `<base>` whose body links every ticket, and do not merge it on its own",
		EpicMergeRule,
		"`" + EpicPRURLColumn + "`",
		"comment `" + EpicPRComment + " <epic-pr-url>` on the epic",
		"move it to the project's review column (In Review) when one exists; otherwise it stays In Progress and the report says so",
		"leaves deleting the epic branch to the human",
		"Phase: review",
	} {
		contains(t, step, want)
	}
}

func TestTicketPhases(t *testing.T) {
	got := TicketPhases("main", RoutedReview)
	if len(got) != 7 {
		t.Fatalf("got %d phases, want 7", len(got))
	}
	for i, p := range got {
		if p == "" || strings.Contains(p, "\n") {
			t.Errorf("phase %d is empty or spans lines", i)
		}
	}
	contains(t, got[3], "`git diff origin/main...HEAD`")
	contains(t, got[4], RoutedReview)
}
