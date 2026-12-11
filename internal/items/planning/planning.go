// Package planning holds the planning catalog item: a manual-only action that turns a request
// into a complete, parallel-ready ticket plan. It interviews the user in rounds, finds gaps and
// red flags with its own planner agents (one per rung, drafts climbing like the model ladder),
// keeps the plan in a SQLite store under .plans, and writes Kaneo epics and stories when the
// kaneo item is installed and its MCP answers. Each comment gives its TypeScript source under
// src/ in the 0.26.0 CLI; the multi-line texts render from content/planning.
package planning

import (
	"fmt"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Planning is the item's id and the action's name (planning.ts PLANNING).
const Planning = "planning"

// PlanningGuardName is the planning guard hook's name, run as `agi hook planning-guard` (the
// guard's file name, planning.ts PLANNING_GUARD_FILE, becomes this name in the Go port).
const PlanningGuardName = "planning-guard"

// description is the action's summary (planning.ts DESCRIPTION).
const description = "Plan a project, epic, feature, fix or ticket with you: ask only the questions that matter, each with a recommended answer, find gaps and red flags, then write ready-to-run tickets (Kaneo epics in parallel waves when installed) without changing any file outside .plans/."

// ReadOnlySentence says what a planning run may change (planning.ts READ_ONLY_SENTENCE).
const ReadOnlySentence = "This run is read-only: it changes no file outside .plans/ and no tracker item except this plan's own epics and stories."

// NotAuthorizationSentence is runtime-neutral: it names no command, so it reads the same on
// every runtime (planning.ts NOT_AUTHORIZATION_SENTENCE).
const NotAuthorizationSentence = "A planning report is not authorization to implement; its next command belongs to a fresh session."

// PlanningBlockHeading heads the always-on instructions block (planning.ts
// PLANNING_BLOCK_HEADING).
const PlanningBlockHeading = "## Planning stays planning"

// PlanningInstructionsBlock is the always-on instructions block. It is runtime-neutral, so
// runtimes that share one AGENTS.md get the same text, and it reuses the skill's read-only
// sentence word for word (planning.ts PLANNING_INSTRUCTIONS_BLOCK).
const PlanningInstructionsBlock = PlanningBlockHeading + "\n\nWhile a `" + Planning + "` run is active:\n\n- " + ReadOnlySentence + "\n- " + NotAuthorizationSentence + "\n- After the report, stop: do not edit files, run commands that change the repository, or start writer agents."

// EpicIDPlaceholder stands for the epic id in the brief command the report offers
// (planning.ts EPIC_ID_PLACEHOLDER).
const EpicIDPlaceholder = "<EPIC-ID>"

const (
	stopDone   = "Planning done."
	stopPrefix = stopDone + " Start the work in a fresh session: "
)

// Stops is the line that ends the report, one per set of installed follow-up commands.
type Stops struct{ Both, Brief, Continue, None string }

// StopLines returns the lines that end the report (planning.ts stopLines).
func StopLines(runtime tiers.Runtime) Stops {
	b := actionCommand(runtime, content.Brief)
	c := actionCommand(runtime, content.Continue)
	return Stops{
		Both:     stopPrefix + b + " " + EpicIDPlaceholder + " or " + c + ".",
		Brief:    stopPrefix + b + " " + EpicIDPlaceholder + ".",
		Continue: stopPrefix + c + ".",
		None:     stopDone + " Work the tickets by hand from the store in a fresh session.",
	}
}

// PlanKind is a plan kind: how many sub-agents may run at once, and the planner rung a draft
// starts on.
type PlanKind struct {
	Name   string
	FanOut int
	Start  tiers.Tier
}

// PlanKinds lists the plan kinds in order (planning.ts PLAN_KINDS).
var PlanKinds = []PlanKind{
	{"fix", 1, tiers.Fast},
	{"ticket", 1, tiers.Fast},
	{"feat", 2, tiers.Balanced},
	{"epic", 3, tiers.Balanced},
	{"project", 5, tiers.Deep},
}

// kindNames returns the plan kind names, in order (planning.ts KIND_NAMES).
func kindNames() []string {
	var names []string
	for _, k := range PlanKinds {
		names = append(names, k.Name)
	}
	return names
}

// PlanningHint is the action's argument hint (planning.ts PLANNING_HINT).
var PlanningHint = "[" + strings.Join(kindNames(), " | ") + "] <what to plan>"

// PlanStorePath is the plan store: one folder per month and per plan, in the repository root
// (planning.ts PLAN_STORE_PATH).
const PlanStorePath = content.PlansDir + "/<MM-yyyy>/<plan-title>/" + content.PlanDB

// GapTitlePrefix starts the title of the ticket an open gap becomes when the user asks to
// write the tickets (planning.ts GAP_TITLE_PREFIX).
const GapTitlePrefix = "Gap: "

// GapLabel labels a gap ticket (planning.ts GAP_LABEL).
const GapLabel = "gap"

// gapLabelColor is the gap label's color (planning.ts GAP_LABEL_COLOR).
const gapLabelColor = "#EC4899"

// Story sizes on the kaneo-work-tracking point scale: anything larger is split first
// (planning.ts GAP_SIZE, MAX_STORY_SIZE, STORY_SIZES).
const (
	gapSize      = "P1"
	maxStorySize = "P5"
)

var storySizes = []string{gapSize, "P2", "P3", maxStorySize}

// StorePathRule says the planning guard cannot follow a shell variable, so a store path held in
// one is denied (planning.ts STORE_PATH_RULE).
const StorePathRule = "Write the store path out in full in every shell command, never through a shell variable: the planning guard cannot follow a variable and denies the command."

// quoted returns each item as a single-quoted SQL literal, joined by ", ".
func quoted(items []string) string {
	var out []string
	for _, s := range items {
		out = append(out, "'"+s+"'")
	}
	return strings.Join(out, ", ")
}

type planSchemaData struct {
	StoreWritePrefix, Kinds, Sizes, SessionsSchema string
}

// PlanSchema returns the plan store's schema. Every statement is idempotent, so running it on
// an existing store is safe, though it adds no column to an existing table: that is the store
// migration's job. The `waves` view layers open tickets by their unfinished blockers and leaves
// out every ticket in a dependency cycle or behind one (`stuck`), since none of them can start
// (planning.ts PLAN_SCHEMA).
func PlanSchema() string {
	return content.MustRender("planning/plan-schema.md.tmpl", planSchemaData{
		StoreWritePrefix: content.StoreWritePrefix,
		Kinds:            quoted(kindNames()),
		Sizes:            quoted(storySizes),
		SessionsSchema:   loop.StoreMigration.Sessions,
	})
}

// lenses is what the gap reviewers look at; a capped fan-out gives one reviewer several lenses
// (planning.ts LENSES).
var lenses = [][2]string{
	{"scope", "the outcome, who it is for, what is in and out, criteria a test or a person can check"},
	{"design", "architecture, data model, the layer each change belongs to, coupling, code smells in the code it touches, migrations"},
	{"risk", "security, permissions, privacy, data loss, money, concurrency, public contracts"},
	{"delivery", "tests, CI, rollout and feature flags, rollback, observability, ticket sizes, dependency cycles"},
	{"experience", "UI, the design system, accessibility, motion, performance as users feel it"},
}

// claudeQuestionTool is Claude's tool for asking the user a question with options (planning.ts
// CLAUDE_QUESTION_TOOL).
const claudeQuestionTool = "AskUserQuestion"

// roundSize is the most questions one round asks, which is also what one AskUserQuestion call
// holds (planning.ts ROUND_SIZE).
const roundSize = 4

// PlannerPrefix starts the name of each planner sub-agent: `planner-fast` and so on
// (planning.ts PLANNER_PREFIX).
const PlannerPrefix = "planner-"

// PlannerName returns the planner agent's name on a rung (planning.ts plannerName).
func PlannerName(tier tiers.Tier) string { return PlannerPrefix + string(tier) }

// DraftPhase opens drafting handoffs: any rung may draft, so the brief guard allows it
// (planning.ts DRAFT_PHASE).
const DraftPhase = "draft"

// The first line of a planner's draft reply, and of a review's (planning.ts DRAFT_STATUS,
// REVIEW_VERDICT).
const (
	DraftStatusDone     = "STATUS: done"
	DraftStatusEscalate = "STATUS: escalate"
	ReviewVerdictPass   = "Verdict: pass"
	ReviewVerdictRevise = "Verdict: revise"
)

// draftLens is the lens review findings about a draft are recorded under (planning.ts
// DRAFT_LENS).
const draftLens = "draft"

// plannerRole is what each planner's description says about its rung (planning.ts
// PLANNER_ROLE).
var plannerRole = map[tiers.Tier]string{
	tiers.Fast:     "First rung for fix and ticket plans.",
	tiers.Balanced: "First rung for feat and epic plans; second after the fast planner's draft failed review.",
	tiers.Deep:     "Classifies requests and reviews every plan; drafts projects, and other plans after the balanced planner's draft failed review.",
}

// plannerTierNote is the last paragraph of each planner's body (planning.ts
// PLANNER_TIER_NOTE).
var plannerTierNote = map[tiers.Tier]string{
	tiers.Fast:     "You are the fast planner. When the plan needs more reasoning than a small change, reply `" + DraftStatusEscalate + "` early: that costs less than a weak draft.",
	tiers.Balanced: "You are the balanced planner. When the handoff lists issues from an earlier draft, fix each one and avoid repeating its cause.",
	tiers.Deep:     "You are the deep planner, the last rung: cheaper planners may already have failed this draft. Read every issue the handoff lists, be thorough, and still keep the reply short.",
}

// PlannerDescription returns a planner agent's description; an empty model reads "session
// model" (planning.ts plannerDescription).
func PlannerDescription(tier tiers.Tier, model string) string {
	if model == "" {
		model = "session model"
	}
	return "Planning specialist for the " + Planning + " action (" + model + "). Drafts ticket plans into the plan store and reviews them. " + plannerRole[tier]
}

// code wraps text in backticks (planning.ts code).
func code(text string) string { return "`" + text + "`" }

func codes(items []string) string {
	var out []string
	for _, s := range items {
		out = append(out, code(s))
	}
	return strings.Join(out, ", ")
}

type plannerData struct {
	Planning, PhasePlan, PhaseDraft, PhaseReview, StoreWritePrefix, StorePathRule string
	MaxStorySize, StorySizes, WaveRule, TierNote                                  string
	DraftDone, DraftEscalate, VerdictPass, VerdictRevise                          string
}

// PlannerBody returns a planner agent's prompt body (planning.ts plannerBody).
func PlannerBody(tier tiers.Tier) string {
	return content.MustRender("planning/planner.md.tmpl", plannerData{
		Planning: Planning, PhasePlan: loop.Phase("plan"), PhaseDraft: loop.Phase(DraftPhase),
		PhaseReview: loop.Phase("review"), StoreWritePrefix: content.StoreWritePrefix,
		StorePathRule: StorePathRule, MaxStorySize: maxStorySize, StorySizes: codes(storySizes),
		WaveRule: content.WaveRule, TierNote: plannerTierNote[tier],
		DraftDone: DraftStatusDone, DraftEscalate: DraftStatusEscalate,
		VerdictPass: ReviewVerdictPass, VerdictRevise: ReviewVerdictRevise,
	}) + "\n"
}

type planningData struct {
	Frontmatter, Args, KindsCode, ReadOnly, CallName, Planners, Deep, Fast, FastModel string
	Scribe, Caps, PhasePlan, PhaseDraft, PhaseReview, KaneoItem, KaneoSkill           string
	Continue, Brief, LadderItem, ContParallel, BriefEpic, KindNames, MaxStorySize     string
	RoundSize                                                                         int
	Ask, Starts, Lenses, TouchesLine, DraftDone, DraftEscalate, VerdictPass           string
	VerdictRevise, DraftLens, Cont, GapTitlePrefix, GapSize, GapLabel, GapLabelColor  string
	EpicTitlePrefix, StopBoth, StopBrief, StopContinue, StopNone, PlanStorePath       string
	PlanSchema, StoreWritePrefix, PythonFallback, StorePathRule                       string
	Migration                                                                         loop.Migration
}

// PlanningMarkdown returns the action's text for a runtime, naming the models of the three
// rungs (planning.ts planningMarkdown).
func PlanningMarkdown(runtime tiers.Runtime, models content.Models) string {
	cmd := actionCommand(runtime, Planning)
	cont := actionCommand(runtime, content.Continue)
	brief := actionCommand(runtime, content.Brief)
	s := StopLines(runtime)
	args := "Argument: `$ARGUMENTS`."
	if runtime == tiers.Codex {
		args = fmt.Sprintf("Argument: the user's message after %s.", code(cmd))
	}
	ask := "in one message, numbered, with lettered options"
	if runtime == tiers.Claude {
		ask = "with the " + claudeQuestionTool + " tool"
	}
	var planners, caps, starts, lensLines []string
	for _, tier := range tiers.Tiers {
		planners = append(planners, code(PlannerName(tier))+" ("+models.For(tier)+")")
	}
	for _, k := range PlanKinds {
		caps = append(caps, fmt.Sprintf("%s %d", k.Name, k.FanOut))
		starts = append(starts, k.Name+" "+code(PlannerName(k.Start)))
	}
	for _, l := range lenses {
		lensLines = append(lensLines, "   - **"+l[0]+"**: "+l[1]+".")
	}
	return content.MustRender("planning/planning.md.tmpl", planningData{
		Frontmatter: actionFrontmatter(runtime, Planning, description, PlanningHint),
		Args:        args, KindsCode: codes(kindNames()), ReadOnly: ReadOnlySentence,
		CallName: content.Call(runtime, "<name>"), Planners: strings.Join(planners, ", "),
		Deep: PlannerName(tiers.Deep), Fast: tiers.AgentName(tiers.RoleRead, tiers.Fast),
		FastModel: models.Fast, Scribe: content.Scribe, Caps: strings.Join(caps, ", "),
		PhasePlan: loop.Phase("plan"), PhaseDraft: loop.Phase(DraftPhase), PhaseReview: loop.Phase("review"),
		KaneoItem: content.KaneoItem, KaneoSkill: content.KaneoSkill, Continue: content.Continue,
		Brief: content.Brief, LadderItem: content.LadderItem,
		ContParallel: cont + " " + content.ParallelWave, BriefEpic: brief + " " + EpicIDPlaceholder,
		KindNames: strings.Join(kindNames(), " / "), MaxStorySize: maxStorySize, RoundSize: roundSize,
		Ask: ask, Starts: strings.Join(starts, ", "), Lenses: strings.Join(lensLines, "\n"),
		TouchesLine: content.TouchesLine, DraftDone: DraftStatusDone, DraftEscalate: DraftStatusEscalate,
		VerdictPass: ReviewVerdictPass, VerdictRevise: ReviewVerdictRevise, DraftLens: draftLens,
		Cont: cont, GapTitlePrefix: GapTitlePrefix, GapSize: gapSize, GapLabel: GapLabel,
		GapLabelColor: gapLabelColor, EpicTitlePrefix: content.EpicTitlePrefix,
		StopBoth: s.Both, StopBrief: s.Brief, StopContinue: s.Continue, StopNone: s.None,
		PlanStorePath: PlanStorePath, PlanSchema: PlanSchema(), StoreWritePrefix: content.StoreWritePrefix,
		PythonFallback: content.StorePythonFallback(), StorePathRule: StorePathRule, Migration: loop.StoreMigration,
	}) + "\n"
}

// Outputs lists every text the planning item renders from content/planning. Each is a
// function's text, named after its TypeScript function.
func Outputs() []content.Output {
	const kind = content.Kind("text")
	return []content.Output{
		{Kind: kind, Name: "planningMarkdown", Template: "planning/planning.md.tmpl"},
		{Kind: kind, Name: "plannerBody", Template: "planning/planner.md.tmpl"},
		{Kind: kind, Name: "PLAN_SCHEMA", Template: "planning/plan-schema.md.tmpl"},
	}
}
