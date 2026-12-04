package content

import (
	"fmt"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// SkillName is the name of the routing skill and of the instructions block (TS SKILL_NAME).
const SkillName = "model-ladder"

// Models holds the model label shown for each rung.
type Models struct{ Fast, Balanced, Deep string }

// For returns the model label of a tier.
func (m Models) For(t tiers.Tier) string {
	switch t {
	case tiers.Fast:
		return m.Fast
	case tiers.Balanced:
		return m.Balanced
	default:
		return m.Deep
	}
}

// LadderModels builds the model label of each rung for a runtime. Codex, and any rung that
// inherits the session model, shows the model with its effort.
func LadderModels(runtime tiers.Runtime, m tiers.TierMap) Models {
	name := func(t tiers.Tier) string {
		tm := m[t]
		if runtime == tiers.Codex || tm.Model == "" {
			model := tm.Model
			if model == "" {
				model = "session model"
			}
			return fmt.Sprintf("%s, %s effort", model, tm.Effort)
		}
		return tm.Model
	}
	return Models{Fast: name(tiers.Fast), Balanced: name(tiers.Balanced), Deep: name(tiers.Deep)}
}

// callData feeds the how-to-call fragment: Example is the agent name its sentence cites.
type callData struct {
	Runtime tiers.Runtime
	Example string
}

type skillData struct {
	callData
	Models   Models
	MinLines int
	Tiers    []tiers.Tier
	Roles    []tiers.Role
}

type orchestratorData struct {
	callData
	Models Models
}

type agentData struct {
	Role tiers.Role
	Tier tiers.Tier
}

// SkillMarkdown renders the routing skill for a runtime. minLines is the file length above
// which a read goes to a ladder agent.
func SkillMarkdown(runtime tiers.Runtime, models Models, minLines int) string {
	return MustRender("ladder/skill.md.tmpl", skillData{
		callData: callData{runtime, tiers.AgentName(tiers.RoleRead, tiers.Fast)},
		Models:   models, MinLines: minLines, Tiers: tiers.Tiers, Roles: tiers.Roles,
	})
}

// InstructionsBlock renders the always-on instructions block. Unlike the skill it has no
// trailing newline.
func InstructionsBlock(runtime tiers.Runtime, minLines int) string {
	return MustRender("ladder/block.md.tmpl", skillData{
		callData: callData{runtime, tiers.AgentName(tiers.RoleRead, tiers.Fast)},
		MinLines: minLines,
	})
}

// AgentBody renders the prompt of the ladder agent for a role and tier: the role's rules,
// the tier note and the team section.
func AgentBody(role tiers.Role, tier tiers.Tier) string {
	return MustRender("ladder/agent-"+string(role)+templateSuffix, agentData{role, tier})
}

// OrchestratorBody renders the prompt of the orchestrator, the deep lead that decides and
// reviews while ladder agents do the I/O.
func OrchestratorBody(runtime tiers.Runtime, models Models) string {
	return MustRender("ladder/orchestrator.md.tmpl", orchestratorData{
		callData: callData{runtime, tiers.AgentName(tiers.RoleExplore, tiers.Fast)},
		Models:   models,
	})
}

// TeamSection renders the section every agent carries, naming who does what so an agent can
// hand work that is not its own to the right one.
func TeamSection() string { return MustRender("shared/team.md.tmpl", nil) }

// ReviewByRisk says which reviewer rung each risk calls for: the riskier the change, the
// smarter the reviewer.
func ReviewByRisk() string { return MustRender("shared/review-by-risk.md.tmpl", nil) }

var roleSummary = map[tiers.Role]string{
	tiers.RoleRead:     "Read-only: answers questions about many or large files, logs and test output with terse path:line bullets, so their contents stay out of the main context.",
	tiers.RoleExplore:  "Read-only: maps unfamiliar code (entry points, flows, change points, covering tests) with path:line bullets before work starts there.",
	tiers.RoleResearch: "Searches the web for one exact question (docs, APIs, versions, errors) and returns only the answer with its source URLs.",
	tiers.RoleDesign:   "Reads, queries and extracts Figma designs completely and returns the exact design rules: spacing, sizes, radii, borders, shadows, colors, typography, motion, states and tokens. Never edits repository files.",
	tiers.RoleUX:       "Never edits files: analyzes user flows from code and designs: clicks and steps from point A to point B, every edge case, and how the application must recover so users never land in an incorrect state.",
	tiers.RoleEdit:     "Writes code from a short spec and a reference file (tests, boilerplate, config, mechanical edits) and runs one verify command.",
	tiers.RoleReview:   "Read-only: reviews a diff another agent wrote against its criteria and risk, and returns findings with path:line, severity, fix and edit rung.",
}

var tierWhen = map[tiers.Tier]string{
	tiers.Fast:     "First rung.",
	tiers.Balanced: "Second rung: use after the fast rung replies partial/escalate or for multi-step work.",
	tiers.Deep:     "Last rung: use only after the balanced rung failed.",
}

// AgentDescription returns the one-line description of a ladder agent. An empty model reads
// "session model".
func AgentDescription(role tiers.Role, tier tiers.Tier, model string) string {
	if model == "" {
		model = "session model"
	}
	return fmt.Sprintf("Model ladder %s agent (%s). %s %s", role, model, roleSummary[role], tierWhen[tier])
}

// OrchestratorDescription returns the one-line description of the orchestrator agent. An
// empty model reads "session model".
func OrchestratorDescription(model string) string {
	if model == "" {
		model = "session model"
	}
	return fmt.Sprintf("Model ladder orchestrator (%s, always the deep rung). Leads one unit of work, such as a ticket in its own worktree: plans it, hands every read, exploration, research, edit and review to the cheapest capable ladder agent, climbs when a reply falls short, and reviews the final result itself.", model)
}
