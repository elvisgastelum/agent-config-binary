// Package loop holds the texts that describe how one ticket is built between its branch and
// its PR, and how a plan store is reached when a ticket is not in Kaneo. The continue and
// brief items share them. Each comment gives its TypeScript source under src/ in the 0.26.0
// CLI; the multi-line texts render from content/loop.
package loop

import (
	"strings"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// PhasePrefix opens every delegated handoff, so the guard and the user can check its phase
// (loop.ts PHASE_PREFIX).
const PhasePrefix = "Phase:"

// Phase returns the handoff line that names a phase (loop.ts phase).
func Phase(name string) string { return PhasePrefix + " " + name }

// KaneoPRLine is the first line of a PR body for a Kaneo ticket (loop.ts KANEO_PR_LINE).
const KaneoPRLine = "Kaneo: [<IDENTIFIER> — <ticket title>](<ticket URL>)"

// StorePRLine returns the first line of a PR body for a store ticket (loop.ts storePrLine).
func StorePRLine() string {
	return "Plan: <ID> — <title> (" + content.PlansDir + "/<MM-yyyy>/<slug>/" + content.PlanDB + ")"
}

// EpicBranchLine is the brief's `## Epic` line that names the epic branch (loop.ts
// EPIC_BRANCH_LINE).
const EpicBranchLine = "Epic branch:"

// NoEpicBranch is the epic branch line's value when a brief has no epic branch (loop.ts
// NO_EPIC_BRANCH).
const NoEpicBranch = "none"

// EpicBaseRule is how the loop picks the epic branch's base (loop.ts EPIC_BASE_RULE).
const EpicBaseRule = "`dev` when `origin/dev` exists, else the default branch"

// Placeholders the brief keeps as written in its loop: the run fills them in (loop.ts
// EPIC_BRANCH_PLACEHOLDER, BASE_PLACEHOLDER, EPIC_PR_URL_PLACEHOLDER).
const (
	EpicBranchPlaceholder = "<epic-branch>"
	BasePlaceholder       = "<base>"
	EpicPRURLPlaceholder  = "<epic-pr-url>"
)

// EpicBaseResolve is how an epic-branch run resolves the base once (loop.ts
// EPIC_BASE_RESOLVE).
const EpicBaseResolve = "The parent resolves `" + BasePlaceholder + "` from the line's base rule once per run (after `git fetch origin`: " + EpicBaseRule + ") when it creates the epic branch, or on its first use in a run when the branch already exists, says which base it took, and uses that result for every later step of the run."

// EpicBranchCreate is how an epic-branch run creates the epic branch (loop.ts
// EPIC_BRANCH_CREATE).
const EpicBranchCreate = "The parent creates and pushes `origin/" + EpicBranchPlaceholder + "` from `origin/" + BasePlaceholder + "` once, before the first worktree, when it is missing, and reuses it otherwise."

// EpicBranchMergeOverride is what an epic-branch brief overrides in the /continue parallel mode
// it runs (loop.ts EPIC_BRANCH_MERGE_OVERRIDE).
const EpicBranchMergeOverride = "Every step of the run's parallel mode that merges or checks out the default branch uses `origin/" + EpicBranchPlaceholder + "` instead: each worktree is added from `origin/" + EpicBranchPlaceholder + "`, the merge loop runs `git merge origin/" + EpicBranchPlaceholder + "` in each ticket's worktree, and the cleanup runs `git checkout " + EpicBranchPlaceholder + " && git pull`, so the epic branch stays checked out."

// EpicPRComment starts the scribe comment that gives a Kaneo epic its epic PR URL (loop.ts
// EPIC_PR_COMMENT).
const EpicPRComment = "Epic PR:"

// AwaitingHumanMerge is the epic's status while its epic PR waits for the user (loop.ts
// AWAITING_HUMAN_MERGE).
const AwaitingHumanMerge = "awaiting human merge"

// EpicMergeRule says who merges the epic PR, and when (loop.ts EPIC_MERGE_RULE).
const EpicMergeRule = "The agent merges the epic PR only after the user approves it in the chat; until then its status is `" + AwaitingHumanMerge + "`. After the approved merge, the Kaneo epic moves to Done and a store epic is reported merged."

// RoutedReview is the brief's recommended review routing: the reviewer's rung follows the
// diff's risk (loop.ts ROUTED_REVIEW). The agent names are tiers.AgentName("review", rung).
const RoutedReview = "none and low risk: `ladder-reviewer-balanced`; medium and high: `ladder-reviewer-deep`"

type prDeliveryData struct {
	KaneoPRLine, StorePRLine, PlansDir string
}

// PRDelivery returns how a ticket's PR body starts, and what its owner records after opening
// it (loop.ts prDelivery).
func PRDelivery() string {
	return content.MustRender("loop/pr-delivery.md.tmpl", prDeliveryData{KaneoPRLine, StorePRLine(), content.PlansDir})
}

type epicClosingData struct {
	Reviewer, Epic, Base, ReviewPhase, MergeRule, EpicPRURLColumn string
	EpicPRComment, EpicPRURLPlaceholder, AwaitingHumanMerge       string
}

// EpicClosingStep returns what the loop does when the queue of an epic-branch brief is empty:
// the deep Done-when review over the whole epic branch, then one epic PR that waits for the
// user (loop.ts epicClosingStep).
func EpicClosingStep(reviewer string) string {
	return content.MustRender("loop/epic-closing-step.md.tmpl", epicClosingData{
		Reviewer: reviewer, Epic: EpicBranchPlaceholder, Base: BasePlaceholder,
		ReviewPhase: Phase("review"), MergeRule: EpicMergeRule, EpicPRURLColumn: EpicPRURLColumn,
		EpicPRComment: EpicPRComment, EpicPRURLPlaceholder: EpicPRURLPlaceholder,
		AwaitingHumanMerge: AwaitingHumanMerge,
	})
}

type ticketPhasesData struct {
	Branch, Review string
	Phase          map[string]string
}

// TicketPhases returns the phases one ticket goes through between its branch and its PR:
// explore, plan, edit, risk, review, fix and the final check (loop.ts ticketPhases).
func TicketPhases(branch, review string) []string {
	phases := map[string]string{}
	for _, name := range []string{"explore", "plan", "edit", "risk", "review", "fix"} {
		phases[name] = Phase(name)
	}
	text := content.MustRender("loop/ticket-phases.md.tmpl", ticketPhasesData{branch, review, phases})
	return strings.Split(text, "\n")
}

type modelRoutingData struct {
	Runtime          tiers.Runtime
	Models           content.Models
	Review           string
	StoreWritePrefix string
}

// ModelRouting returns the table of which agent runs each phase, and how workers reach a rung
// without an agent tool (loop.ts modelRouting).
func ModelRouting(runtime tiers.Runtime, models content.Models, review string) string {
	return content.MustRender("loop/model-routing.md.tmpl", modelRoutingData{runtime, models, review, content.StoreWritePrefix})
}

// Outputs lists every text the loop renders from content/loop. Each is a function's text,
// named after its TypeScript function.
func Outputs() []content.Output {
	const kind = content.Kind("text")
	return []content.Output{
		{Kind: kind, Name: "prDelivery", Template: "loop/pr-delivery.md.tmpl"},
		{Kind: kind, Name: "epicClosingStep", Template: "loop/epic-closing-step.md.tmpl"},
		{Kind: kind, Name: "ticketPhases", Template: "loop/ticket-phases.md.tmpl"},
		{Kind: kind, Name: "modelRouting", Template: "loop/model-routing.md.tmpl"},
		{Kind: kind, Name: "storeAccess", Template: "loop/store-access.md.tmpl"},
	}
}
