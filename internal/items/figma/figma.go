// Package figma is the figma-source-of-truth catalog item: a mode per track, the skill that
// holds every rule (the gates, the plan store tables, traceability, the design check), and the
// short sections /planning, /brief and /continue render when the item is installed at their
// scope. Figma is only read. It ports figma.ts and the item entry of catalog.ts of the 0.26.0
// CLI; the multi-line texts render from content/figma.
package figma

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/items/planning"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func init() {
	catalog.Register(Item())
	catalog.RegisterComposer(catalog.Composer{
		Item:    FigmaItem,
		Targets: ComposedItems(),
		Section: section,
	})
}

// FigmaItem is the catalog item's ID (figma.ts FIGMA_ITEM).
const FigmaItem = "figma-source-of-truth"

// FigmaSkill is the name of the skill the item installs (figma.ts FIGMA_SKILL).
const FigmaSkill = FigmaItem

// SectionHeading heads the section the actions render (figma.ts FIGMA_SECTION_HEADING).
const SectionHeading = "## Figma source of truth"

// Tracks are the kinds of work a ticket or plan belongs to; other is work no screen is
// involved in (figma.ts FIGMA_TRACKS).
var Tracks = []string{"design-led", "frontend", "backend", "other"}

// Modes are the modes a track takes (figma.ts FIGMA_MODES).
var Modes = []string{"required", "suggested", "off"}

// DefaultModes are the modes of a first install: design-led work starts in Figma, the rest is
// tried out as suggested (figma.ts FIGMA_DEFAULT_MODES).
var DefaultModes = map[string]string{
	"design-led": "required",
	"frontend":   "suggested",
	"backend":    "suggested",
	"other":      "off",
}

// The setting naming which tracks end with a human design review, F6 (figma.ts
// HUMAN_REVIEW_KEY, HUMAN_REVIEW_NONE, FIGMA_DEFAULT_HUMAN_REVIEW).
const (
	HumanReviewKey     = "human-review"
	HumanReviewNone    = "none"
	DefaultHumanReview = "design-led"
)

const humanReviewSeparator = ","

// HumanReviewChoices are the values of the human-review setting (figma.ts HUMAN_REVIEW_CHOICES).
func HumanReviewChoices() []string {
	return []string{"design-led", "design-led,frontend", HumanReviewNone}
}

// FlagPrefix starts every flag of the item: CLI flags are global (figma.ts FIGMA_FLAG_PREFIX).
const FlagPrefix = "figma-"

// Flag is the flag of a setting, such as figma-frontend (figma.ts figmaFlag).
func Flag(key string) string { return FlagPrefix + key }

// Flags are the flags of every setting (figma.ts FIGMA_FLAGS).
func Flags() []string {
	out := make([]string, 0, len(Tracks)+1)
	for _, t := range Tracks {
		out = append(out, Flag(t))
	}
	return append(out, Flag(HumanReviewKey))
}

// GateIDs lists the gates in the order a piece of work meets them (figma.ts FIGMA_GATES keys).
var GateIDs = []string{"F1", "F2", "F3", "F4", "F5", "F6"}

// Gates names each gate (figma.ts FIGMA_GATES).
var Gates = map[string]string{
	"F1": "Inventory",
	"F2": "Design Q&A",
	"F3": "Coverage",
	"F4": "Freshness",
	"F5": "Design check",
	"F6": "Human design review",
}

// GateStatuses are the statuses a gate outcome takes (figma.ts GATE_STATUSES).
var GateStatuses = []string{"passed", "blocked", "waived", "skipped", "degraded"}

// GapKinds are the kinds of gap a design check finds (figma.ts GAP_KINDS).
var GapKinds = []string{"missing", "differs", "extra", "stale", "unverifiable"}

// GapActions are the actions a gap takes (figma.ts GAP_ACTIONS).
var GapActions = []string{"fix", "ask", "defer"}

// AwaitingDesignReview is the epic status while the human design review is open (figma.ts
// AWAITING_DESIGN_REVIEW).
const AwaitingDesignReview = "awaiting design review"

// CoverageView is the view whose rows are what is still missing; F3 passes when it returns
// none (figma.ts COVERAGE_VIEW).
const CoverageView = "figma_coverage"

// CoverageQuery reads the coverage view (figma.ts COVERAGE_QUERY).
const CoverageQuery = "SELECT * FROM " + CoverageView + ";"

// WriteTools are the Figma tools that change a file; the item never calls them (figma.ts
// FIGMA_WRITE_TOOLS).
func WriteTools() []string {
	return []string{"use_figma", "generate_figma_design", "upload_assets", "add_code_connect_map", "send_code_connect_mappings"}
}

// BriefDesignHeading heads the section of the brief that carries the pins, the coverage and
// the trace (figma.ts BRIEF_DESIGN_HEADING).
const BriefDesignHeading = "## Design"

// GateLine starts the brief's line with the gate outcome (figma.ts FIGMA_GATE_LINE).
const GateLine = "Figma gate:"

// DesignPhase is the phase a handoff to a design agent starts with (figma.ts DESIGN_PHASE).
const DesignPhase = "design"

// Resolved is an entry's settings with defaults applied (figma.ts FigmaSettings).
type Resolved struct {
	// Modes is the mode of each track.
	Modes map[string]string
	// HumanReview are the tracks that end with a human design review.
	HumanReview []string
}

// Settings resolves an entry's saved settings, with the defaults for any it lacks or holds in
// an unknown form (figma.ts figmaSettings).
func Settings(saved config.Settings) Resolved {
	modes := make(map[string]string, len(Tracks))
	for _, t := range Tracks {
		if v, _ := saved.Get(t); slices.Contains(Modes, v) {
			modes[t] = v
		} else {
			modes[t] = DefaultModes[t]
		}
	}
	review := DefaultHumanReview
	if v, _ := saved.Get(HumanReviewKey); slices.Contains(HumanReviewChoices(), v) {
		review = v
	}
	humanReview := []string{}
	if review != HumanReviewNone {
		for _, t := range strings.Split(review, humanReviewSeparator) {
			if modes[t] != "off" {
				humanReview = append(humanReview, t)
			}
		}
	}
	return Resolved{Modes: modes, HumanReview: humanReview}
}

// Active reports whether any track has gates: with every track off, the actions render
// nothing (figma.ts figmaActive).
func Active(s Resolved) bool {
	return slices.ContainsFunc(Tracks, func(t string) bool { return s.Modes[t] != "off" })
}

func code(text string) string { return "`" + text + "`" }

func codes(list []string) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = code(s)
	}
	return strings.Join(out, ", ")
}

var (
	designer     = tiers.AgentName(tiers.RoleDesign, tiers.Balanced)
	designerFast = tiers.AgentName(tiers.RoleDesign, tiers.Fast)
	designerDeep = tiers.AgentName(tiers.RoleDesign, tiers.Deep)
	ux           = tiers.AgentName(tiers.RoleUX, tiers.Balanced)
	reviewer     = tiers.AgentName(tiers.RoleReview, tiers.Balanced)
)

func on(s Resolved, track string) bool { return s.Modes[track] != "off" }

// screenTracks are the tracks whose design check compares screens, among those that are on
// (figma.ts screenTracks).
func screenTracks(s Resolved) []string {
	var out []string
	for _, t := range []string{"frontend", "design-led"} {
		if on(s, t) {
			out = append(out, t)
		}
	}
	return out
}

// checkers says who runs the design check for each track that is on, as a sentence fragment
// (figma.ts checkers).
func checkers(s Resolved) string {
	screens := screenTracks(s)
	var parts []string
	if len(screens) > 0 {
		parts = append(parts, code(designer)+" for "+strings.Join(screens, " and ")+" tickets")
	}
	if on(s, "backend") {
		parts = append(parts, code(reviewer)+" for backend tickets")
	}
	return strings.Join(parts, " and ")
}

// routingRows are the brief's routing rows for the design check, one per kind of check that is
// on (figma.ts routingRows).
func routingRows(s Resolved) string {
	screens := screenTracks(s)
	var rows []string
	if len(screens) > 0 {
		rows = append(rows, "`design check ("+strings.Join(screens, ", ")+")` → "+code(designer))
	}
	if on(s, "backend") {
		rows = append(rows, "`design check (backend)` → "+code(reviewer))
	}
	if len(rows) == 0 {
		return ""
	}
	return "\n\n  Its `## Model routing` adds " + strings.Join(rows, " and ") + "."
}

// reviewedTracks are the tracks the human review covers, as a sentence fragment (figma.ts
// reviewedTracks).
func reviewedTracks(s Resolved) string {
	if len(s.HumanReview) > 0 {
		return strings.Join(s.HumanReview, ", ")
	}
	return HumanReviewNone
}

// ModeSummary is one line naming each track's mode and the tracks with a human design review
// (figma.ts modeSummary).
func ModeSummary(s Resolved) string {
	parts := make([]string, len(Tracks))
	for i, t := range Tracks {
		parts[i] = t + " " + code(s.Modes[t])
	}
	return "Modes here: " + strings.Join(parts, ", ") + "; human design review (F6): " + reviewedTracks(s) + "."
}

func quoted(list []string) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = "'" + s + "'"
	}
	return strings.Join(out, ", ")
}

// Schema is the tables the item adds to a plan store. Every statement is idempotent and none
// changes an existing table, so a store without the item stays as it was and running it twice
// is safe. figma_coverage lists what is still missing, one row per problem (figma.ts
// FIGMA_SCHEMA).
func Schema() string {
	return `CREATE TABLE IF NOT EXISTS figma_tracks (
  scope TEXT PRIMARY KEY,
  track TEXT NOT NULL CHECK (track IN (` + quoted(Tracks) + `)),
  reason TEXT NOT NULL,
  decided_by TEXT NOT NULL CHECK (decided_by IN ('user', 'recommendation'))
);
CREATE TABLE IF NOT EXISTS figma_designs (
  id TEXT PRIMARY KEY,
  url TEXT NOT NULL,
  file_key TEXT NOT NULL,
  node_id TEXT,
  scope_kind TEXT NOT NULL CHECK (scope_kind IN ('page', 'section', 'frame', 'node', 'board', 'spec')),
  name TEXT NOT NULL,
  version TEXT,
  checked_at TEXT NOT NULL DEFAULT (datetime('now')),
  status TEXT NOT NULL DEFAULT 'in_scope' CHECK (status IN ('candidate', 'in_scope', 'out_of_scope', 'stale', 'superseded')),
  reason TEXT
);
CREATE TABLE IF NOT EXISTS figma_elements (
  id TEXT PRIMARY KEY,
  design_id TEXT NOT NULL REFERENCES figma_designs(id),
  node_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('screen', 'state', 'transition', 'copy', 'field', 'action', 'validation', 'permission', 'data', 'component', 'token')),
  screen_id TEXT REFERENCES figma_elements(id),
  label TEXT NOT NULL,
  value TEXT,
  status TEXT NOT NULL DEFAULT 'in_scope' CHECK (status IN ('in_scope', 'out_of_scope', 'deferred')),
  reason TEXT,
  deferred_to TEXT REFERENCES tickets(id) ON DELETE SET NULL,
  CHECK (status = 'in_scope' OR reason IS NOT NULL)
);
CREATE TABLE IF NOT EXISTS figma_states (
  screen_id TEXT NOT NULL REFERENCES figma_elements(id),
  state TEXT NOT NULL CHECK (state IN ('empty', 'loading', 'error', 'success')),
  source TEXT NOT NULL CHECK (source IN ('node', 'decision', 'not_applicable')),
  element_id TEXT REFERENCES figma_elements(id),
  decision_id INTEGER REFERENCES decisions(id),
  PRIMARY KEY (screen_id, state)
);
CREATE TABLE IF NOT EXISTS figma_requirements (
  id TEXT PRIMARY KEY,
  ticket_id TEXT REFERENCES tickets(id) ON DELETE CASCADE,
  statement TEXT NOT NULL,
  origin TEXT NOT NULL CHECK (origin IN ('figma', 'not_in_figma')),
  decided_by TEXT CHECK (decided_by IN ('user', 'recommendation')),
  decision_id INTEGER REFERENCES decisions(id),
  CHECK (origin = 'figma' OR decided_by IS NOT NULL)
);
CREATE TABLE IF NOT EXISTS figma_trace (
  requirement_id TEXT NOT NULL REFERENCES figma_requirements(id) ON DELETE CASCADE,
  element_id TEXT NOT NULL REFERENCES figma_elements(id),
  PRIMARY KEY (requirement_id, element_id)
);
CREATE TABLE IF NOT EXISTS figma_gates (
  id INTEGER PRIMARY KEY,
  gate TEXT NOT NULL CHECK (gate IN (` + quoted(GateIDs) + `)),
  scope TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN (` + quoted(GateStatuses) + `)),
  reason TEXT,
  decided_by TEXT CHECK (decided_by IN ('user', 'recommendation', 'check')),
  at TEXT NOT NULL DEFAULT (datetime('now')),
  CHECK (status <> 'waived' OR decided_by = 'user')
);
CREATE TABLE IF NOT EXISTS figma_gaps (
  id INTEGER PRIMARY KEY,
  ticket_id TEXT REFERENCES tickets(id) ON DELETE CASCADE,
  epic_id TEXT REFERENCES epics(id) ON DELETE CASCADE,
  element_id TEXT REFERENCES figma_elements(id),
  kind TEXT NOT NULL CHECK (kind IN (` + quoted(append(slices.Clone(GapKinds), "conflict", "change")) + `)),
  expected TEXT,
  actual TEXT,
  severity TEXT NOT NULL CHECK (severity IN ('low', 'medium', 'high')),
  action TEXT NOT NULL CHECK (action IN (` + quoted(GapActions) + `)),
  status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'fixed', 'accepted', 'ticketed', 'dismissed')),
  resolution TEXT
);
CREATE VIEW IF NOT EXISTS ` + CoverageView + ` AS
SELECT 'unconfirmed_design' AS problem, d.id AS item, d.name AS detail
FROM figma_designs d WHERE d.status = 'candidate'
UNION ALL
SELECT 'stale_design', d.id, d.name FROM figma_designs d WHERE d.status = 'stale'
UNION ALL
SELECT 'untraced_element', e.id, e.label FROM figma_elements e
JOIN figma_designs d ON d.id = e.design_id AND d.status IN ('in_scope', 'stale')
WHERE e.status = 'in_scope'
  AND NOT EXISTS (SELECT 1 FROM figma_trace t WHERE t.element_id = e.id)
UNION ALL
SELECT 'untraced_requirement', r.id, r.statement FROM figma_requirements r
WHERE r.origin = 'figma'
  AND NOT EXISTS (SELECT 1 FROM figma_trace t WHERE t.requirement_id = r.id)
UNION ALL
SELECT 'missing_state', s.id || ':' || st.state, s.label
FROM figma_elements s
JOIN figma_designs d ON d.id = s.design_id AND d.status IN ('in_scope', 'stale')
CROSS JOIN (SELECT 'empty' AS state UNION ALL SELECT 'loading' UNION ALL SELECT 'error' UNION ALL SELECT 'success') st
WHERE s.kind = 'screen' AND s.status = 'in_scope'
  AND NOT EXISTS (SELECT 1 FROM figma_states x WHERE x.screen_id = s.id AND x.state = st.state);`
}

// GapReport is the design gap report a design check writes, one per ticket and one for the
// epic (figma.ts GAP_REPORT).
const GapReport = `Design gap report: <ticket or epic> (<track>). Pins: D3 fresh, D4 fresh
Verdict: gaps (<n> fix, <n> ask, <n> defer) | clean

| Gap | Element | Figma | Expected (Figma) | Actual (code) | Kind | Severity | Action |
| --- | --- | --- | --- | --- | --- | --- | --- |
| X1 | E14 empty state | <node URL> | "No invoices yet" and a "Create invoice" button | missing | missing | high | fix |

Not checked: <element, why>`

// BriefDesignTemplate is the section the brief adds after its gaps (figma.ts
// BRIEF_DESIGN_TEMPLATE).
const BriefDesignTemplate = BriefDesignHeading + `

` + GateLine + ` passed | waived (<reason>) | skipped (<reason>) | degraded (<reason>)
Pins: D1 <name> <node URL> (fresh), ...
Design coverage: <traced>/<in scope> elements · <traced>/<from Figma> requirements · <n> stale · <n> unconfirmed neighbors

| R# | Requirement | Ticket | Figma node | Status |
| --- | --- | --- | --- | --- |

### Not in Figma

- R7 <requirement>: decided by the user (<decision>)

### Design follow-ups

- <what Figma should fix or add, with its node>`

type skillData struct {
	Skill, ModeRows, Minimum, PlanningInput, Designer, DesignerFast, DesignerDeep, UX string
	DesignPhase, WriteTools, GateLine, F1When, F1Pass, CoverageQuery, Statuses        string
	ConfirmScope, BackendNeeds, CoverageView, Checks, GapReport, GapKinds             string
	AwaitingReview, StoreWritePrefix, Schema, DesignHeading, BriefDesign              string
	Gates                                                                             map[string]string
}

// SkillMarkdown is the skill: every rule the sections point to, at one place (figma.ts
// figmaSkillMarkdown).
func SkillMarkdown(s Resolved) string {
	rows := make([]string, len(Tracks))
	for i, t := range Tracks {
		review := "no"
		if slices.Contains(s.HumanReview, t) {
			review = "yes"
		}
		rows[i] = "| " + t + " | " + code(s.Modes[t]) + " | " + review + " |"
	}
	var backendNeeds string
	if on(s, "backend") {
		backendNeeds = "\n\n**Backend**: derive what the UI needs, never visual details: fields and their types; lists (page size, sorting, filtering, pagination); actions and the contract each one calls; validation rules and their messages; error states and the errors behind them; controls that depend on permissions; empty results; async work and its progress. Figma decides what users see and can do; engineering decides how (cursor or offset paging, storage, protocols), so those are not design questions."
	}
	designLed := on(s, "design-led")
	d := skillData{
		Skill: FigmaSkill, ModeRows: strings.Join(rows, "\n"),
		Designer: designer, DesignerFast: designerFast, DesignerDeep: designerDeep, UX: ux,
		DesignPhase: loop.Phase(DesignPhase), WriteTools: codes(WriteTools()), GateLine: GateLine,
		CoverageQuery: CoverageQuery, Statuses: codes(GateStatuses), BackendNeeds: backendNeeds,
		CoverageView: CoverageView, GapReport: GapReport, GapKinds: codes(GapKinds),
		AwaitingReview: AwaitingDesignReview, StoreWritePrefix: content.StoreWritePrefix,
		Schema: Schema(), DesignHeading: BriefDesignHeading, BriefDesign: BriefDesignTemplate,
		Gates: Gates,
	}
	if designLed {
		d.Minimum = "a frame, section or node; a page only for the design-led inventory (F1), whose frames the user then confirms. A whole-file link is refused: ask for the page, section or frames."
		d.PlanningInput = "\n- **Design-led planning input**: FigJam boards and spec documents are read as facts (`facts.source` is the node URL); their screens become elements."
		d.F1When = "planning step 2 for design-led work; for the rest, the first of planning or brief that can get the designs"
		d.F1Pass = "every ticket in a gated track has its designs or a recorded waiver; for design-led work the user confirmed the frame list"
		d.ConfirmScope = "\n4. For design-led work, show the frame list and ask the user to confirm the scope."
	} else {
		d.Minimum = "a frame, section or node. A whole-file link is refused: ask for the section or frames."
		d.F1When = "the first of planning or brief that can get the designs"
		d.F1Pass = "every ticket in a gated track has its designs or a recorded waiver"
	}
	var checks []string
	if screens := screenTracks(s); len(screens) > 0 {
		checks = append(checks, "- **"+strings.Join(screens, " and ")+"**: the designer gets the ticket's elements (node IDs), its requirements and the changed files (from `git diff --stat`). It reads those files and `get_screenshot` and `get_design_context` of the nodes, and compares structure, components, states, copy (exactly), tokens, interactions and navigation, validation, permission-dependent controls and the designed breakpoints.")
	}
	if on(s, "backend") {
		checks = append(checks, "- **backend**: "+code(reviewer)+" (`"+loop.Phase("review")+"`) gets the diff range and the ticket's UI-need elements from the store, and compares fields, types and nullability, pagination, sorting and filtering, validation rules and their errors, permission rules, empty results and async behavior. It calls no Figma tool: the stored elements are the snapshot.")
	}
	checks = append(checks, "- Code with no requirement behind it is an `extra` gap.")
	d.Checks = strings.Join(checks, "\n")
	return content.MustRender("figma/skill.md.tmpl", d) + "\n"
}

type sectionData struct {
	Intro, FirstNow, AskLater, PassBefore, CoverageQuery string
	DesignHeading, With, Reviewed, RoutingRows           string
	Gates                                                map[string]string
}

// sectionIntro is the first lines of every section: where the rules are and which modes
// apply (figma.ts sectionIntro).
func sectionIntro(s Resolved, when string) string {
	return SectionHeading + "\n\nLoad the `" + FigmaSkill + "` skill " + when + ": it holds the gates (F1 to F6), the store tables and the rules. " +
		ModeSummary(s) + " Tracks whose mode is `off` skip every gate."
}

// PlanningSection is the Figma lines /planning renders when the item is installed at its
// scope (figma.ts figmaPlanningSection).
func PlanningSection(s Resolved) string {
	designLed := on(s, "design-led")
	var asked []string
	for _, t := range []string{"frontend", "backend"} {
		if on(s, t) {
			asked = append(asked, t)
		}
	}
	d := sectionData{
		Intro: sectionIntro(s, "before step 2"), CoverageQuery: CoverageQuery, Gates: Gates,
		FirstNow:   "For any design the request already names, run",
		PassBefore: "F3 must pass for the designs known before step 7",
	}
	if designLed {
		d.FirstNow = "For design-led work, and for any design the request already names, run"
		d.PassBefore = "For design-led work, F1 to F3 must pass before step 7; elsewhere F3 must pass for the designs known"
	}
	if len(asked) > 0 {
		d.AskLater = "ask for the Figma mockup URLs of every " + strings.Join(asked, " and ") + " story that has none yet (F1); new designs go through F2 and back to step 3. When the user has none yet, record F1 as `blocked` (required) or `skipped` (suggested), and /brief asks again. "
	}
	return content.MustRender("figma/planning.md.tmpl", d)
}

// BriefSection is the Figma lines /brief renders when the item is installed at its scope
// (figma.ts figmaBriefSection).
func BriefSection(s Resolved) string {
	d := sectionData{
		Intro: sectionIntro(s, "before step 1"), Gates: Gates, DesignHeading: BriefDesignHeading,
		Reviewed: reviewedTracks(s), RoutingRows: routingRows(s),
	}
	if c := checkers(s); c != "" {
		d.With = ", with " + c
	}
	return content.MustRender("figma/brief.md.tmpl", d)
}

// ContinueSection is the Figma lines /continue renders when the item is installed at its
// scope (figma.ts figmaContinueSection).
func ContinueSection(s Resolved) string {
	return content.MustRender("figma/continue.md.tmpl", sectionData{
		Intro: sectionIntro(s, "before working a ticket"), Gates: Gates, DesignHeading: BriefDesignHeading,
		Reviewed: reviewedTracks(s),
	})
}

// Outputs lists every text the figma item renders from content/figma.
func Outputs() []content.Output {
	return []content.Output{
		{Kind: content.KindSkill, Name: FigmaSkill, Template: "figma/skill.md.tmpl"},
		{Kind: content.KindBlock, Name: "figma-planning-section", Template: "figma/planning.md.tmpl"},
		{Kind: content.KindBlock, Name: "figma-brief-section", Template: "figma/brief.md.tmpl"},
		{Kind: content.KindBlock, Name: "figma-continue-section", Template: "figma/continue.md.tmpl"},
	}
}

// ComposedItems are the actions that render Figma lines when the item is installed at their
// scope (catalog.ts FIGMA_COMPOSED_ITEMS).
func ComposedItems() []string { return []string{content.Continue, content.Brief, planning.Planning} }

// section is the composer's lines for a target (catalog.ts figmaComposed, withFigma); false
// when every track is off.
func section(_ catalog.Context, entry config.Entry, target string, _ tiers.Runtime) (string, bool) {
	s := Settings(entry.Settings)
	if !Active(s) {
		return "", false
	}
	switch target {
	case content.Continue:
		return ContinueSection(s), true
	case content.Brief:
		return BriefSection(s), true
	case planning.Planning:
		return PlanningSection(s), true
	}
	return "", false
}

var trackMessages = map[string]string{
	"design-led": "Figma for design-led work (planned in Figma first)",
	"frontend":   "Figma for frontend work",
	"backend":    "Figma for backend work (what the UI needs, no visual details)",
	"other":      "Figma for work with no screen (infra, refactors, jobs, hotfixes)",
}

// Item is the figma-source-of-truth catalog item (catalog.ts figmaSourceOfTruth).
func Item() catalog.Item {
	var settings []catalog.Setting
	for _, t := range Tracks {
		settings = append(settings, catalog.Setting{
			Key: t, Flag: Flag(t), Message: trackMessages[t], Placeholder: DefaultModes[t],
			Normalize: catalog.OneOf(Modes...), Choices: slices.Clone(Modes), Default: DefaultModes[t],
		})
	}
	settings = append(settings, catalog.Setting{
		Key: HumanReviewKey, Flag: Flag(HumanReviewKey), Message: "Tracks that end with a human design review",
		Placeholder: DefaultHumanReview, Normalize: catalog.OneOf(HumanReviewChoices()...),
		Choices: HumanReviewChoices(), Default: DefaultHumanReview,
	})
	return catalog.Item{
		ID:          FigmaItem,
		Title:       "Figma source of truth",
		Description: "makes Figma the source of truth for /planning, /brief and /continue at the same scope: a figma-source-of-truth skill and gates that ask for the designs, run the design questions, trace every requirement to a Figma node or mark it not in Figma, check nothing is missing, keep designs fresh and compare the result against Figma; required, suggested or off per track (design-led, frontend, backend, other); Figma is only read",
		Settings:    settings,
		Discover:    func(paths.Paths) map[string]string { return map[string]string{} },
		Ops:         ops,
	}
}

func ops(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
	return []manifest.Op{{
		Kind:      manifest.KindFile,
		Runtime:   runtime,
		Component: "catalog",
		Path:      filepath.Join(catalog.LayoutFor(ctx.Paths, runtime, entry.Project).Skills, FigmaSkill, "SKILL.md"),
		Content:   SkillMarkdown(Settings(entry.Settings)),
		Label:     "figma source of truth skill " + FigmaSkill,
	}}
}
