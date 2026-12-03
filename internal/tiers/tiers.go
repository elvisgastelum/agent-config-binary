// Package tiers defines the ladder: every delegated read or edit starts on the cheapest
// rung that can do it and climbs one rung only when the work comes back incomplete or
// fails verification.
package tiers

// Runtime names a coding-agent runtime the tool configures.
type Runtime string

// Supported runtimes.
const (
	Claude   Runtime = "claude"
	OpenCode Runtime = "opencode"
	Codex    Runtime = "codex"
	Pi       Runtime = "pi"
)

// Runtimes lists every runtime in display order.
var Runtimes = []Runtime{Claude, OpenCode, Codex, Pi}

// Tier is one rung of the ladder.
type Tier string

// Ladder rungs, cheapest first.
const (
	Fast     Tier = "fast"
	Balanced Tier = "balanced"
	Deep     Tier = "deep"
)

// Tiers lists every rung, cheapest first.
var Tiers = []Tier{Fast, Balanced, Deep}

// Role is what a ladder agent does: answer a question, map code, research the web,
// extract design rules, analyze user flows, write, or review.
type Role string

// Ladder agent roles.
const (
	RoleRead     Role = "read"
	RoleExplore  Role = "explore"
	RoleResearch Role = "research"
	RoleDesign   Role = "design"
	RoleUX       Role = "ux"
	RoleEdit     Role = "edit"
	RoleReview   Role = "review"
)

// Roles lists every role in display order.
var Roles = []Role{RoleRead, RoleExplore, RoleResearch, RoleDesign, RoleUX, RoleEdit, RoleReview}

// roleStems is the word each role puts in its agents' names: ladder-explorer-fast,
// ladder-reviewer-deep.
var roleStems = map[Role]string{
	RoleRead:     "read",
	RoleExplore:  "explorer",
	RoleResearch: "researcher",
	RoleDesign:   "designer",
	RoleUX:       "user-experience",
	RoleEdit:     "edit",
	RoleReview:   "reviewer",
}

// Orchestrator is the deep agent that leads one unit of work and hands its reads and
// writes to the ladder.
const Orchestrator = "ladder-orchestrator"

// Effort is the reasoning effort a tier runs at.
type Effort string

// Reasoning efforts.
const (
	EffortLow    Effort = "low"
	EffortMedium Effort = "medium"
	EffortHigh   Effort = "high"
)

// Efforts lists every effort, lowest first.
var Efforts = []Effort{EffortLow, EffortMedium, EffortHigh}

// ReviewLens is a Gentle AI review agent whose model this tool can set.
type ReviewLens string

// Gentle AI review agents.
const (
	LensRisk        ReviewLens = "review-risk"
	LensResilience  ReviewLens = "review-resilience"
	LensReadability ReviewLens = "review-readability"
	LensReliability ReviewLens = "review-reliability"
	LensRefuter     ReviewLens = "review-refuter"
)

// ReviewLenses lists every review lens in display order.
var ReviewLenses = []ReviewLens{LensRisk, LensResilience, LensReadability, LensReliability, LensRefuter}

// TierModel is the model and effort one tier runs with.
type TierModel struct {
	// Model is the model id in the runtime's own syntax; empty means "inherit the session model".
	Model  string `json:"model"`
	Effort Effort `json:"effort"`
}

// TierMap assigns a TierModel to every tier.
type TierMap map[Tier]TierModel

// RuntimeLabels holds the human-readable name of each runtime.
var RuntimeLabels = map[Runtime]string{
	Claude:   "Claude Code",
	OpenCode: "OpenCode",
	Codex:    "Codex",
	Pi:       "Pi",
}

// TierLabels holds the human-readable description of each tier.
var TierLabels = map[Tier]string{
	Fast:     "fast (first try, mechanical work)",
	Balanced: "balanced (multi-step work, first escalation)",
	Deep:     "deep (last resort before the parent takes over)",
}

var claudeIDs = map[Tier]string{
	Fast:     "claude-haiku-5-5",
	Balanced: "claude-sonnet-5-5",
	Deep:     "claude-opus-5-5",
}

var defaultEfforts = map[Tier]Effort{
	Fast:     EffortLow,
	Balanced: EffortMedium,
	Deep:     EffortHigh,
}

// DefaultTierMap returns the default model and effort for each tier on a runtime.
func DefaultTierMap(runtime Runtime) TierMap {
	m := TierMap{}
	for _, t := range Tiers {
		var model string
		switch runtime {
		case Claude:
			model = claudeIDs[t]
		case OpenCode, Pi:
			model = "anthropic/" + claudeIDs[t]
		case Codex:
			// Codex cannot run Claude models: inherit the configured model and scale effort.
			model = ""
		}
		m[t] = TierModel{Model: model, Effort: defaultEfforts[t]}
	}
	return m
}

// DefaultReviewTiers says which rung each Gentle AI review agent runs on. Readability is
// pattern work; the rest need judgment.
var DefaultReviewTiers = map[ReviewLens]Tier{
	LensRisk:        Balanced,
	LensResilience:  Balanced,
	LensReadability: Fast,
	LensReliability: Balanced,
	LensRefuter:     Balanced,
}

// AgentName returns the ladder agent name for a role and tier, such as ladder-reviewer-deep.
func AgentName(role Role, tier Tier) string {
	return "ladder-" + roleStems[role] + "-" + string(tier)
}

// IsRole reports whether value is a known role.
func IsRole(value string) bool { return contains(Roles, value) }

// IsTier reports whether value is a known tier.
func IsTier(value string) bool { return contains(Tiers, value) }

// IsRuntime reports whether value is a known runtime.
func IsRuntime(value string) bool { return contains(Runtimes, value) }

// IsReviewLens reports whether value is a known review lens.
func IsReviewLens(value string) bool { return contains(ReviewLenses, value) }

func contains[T ~string](list []T, value string) bool {
	for _, v := range list {
		if string(v) == value {
			return true
		}
	}
	return false
}
