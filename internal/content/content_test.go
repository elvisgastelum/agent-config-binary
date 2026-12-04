package content

import (
	"regexp"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

var testModels = Models{Fast: "f", Balanced: "b", Deep: "d"}

var descriptionRe = regexp.MustCompile(`(?m)^description: (.*)$`)

func mustContain(t *testing.T, name, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("%s: missing %q", name, want)
	}
}

func TestSkillDescriptionTriggers(t *testing.T) {
	for _, rt := range tiers.Runtimes {
		m := descriptionRe.FindStringSubmatch(SkillMarkdown(rt, testModels, 350))
		if m == nil {
			t.Errorf("%s: no description line", rt)
			continue
		}
		d := m[1]
		if !strings.HasPrefix(d, "ALWAYS use this before") {
			t.Errorf("%s: description %q does not start with %q", rt, d, "ALWAYS use this before")
		}
		for _, w := range []string{"subagent", "reading", "editing"} {
			mustContain(t, string(rt)+" description", d, w)
		}
	}
}

func TestSkillListsRolesAndCommands(t *testing.T) {
	skill := SkillMarkdown(tiers.OpenCode, testModels, 350)
	mustContain(t, "skill", skill, "| Rung | Reads | Explores | Research | Design | UX | Edits | Reviews | Model |")
	mustContain(t, "skill", skill, "| deep | `ladder-read-deep` | `ladder-explorer-deep` | `ladder-researcher-deep` | `ladder-designer-deep` | `ladder-user-experience-deep` | `ladder-edit-deep` | `ladder-reviewer-deep` | d |")
	mustContain(t, "skill", skill, "goes to `ladder-orchestrator` (d)")
	mustContain(t, "skill", skill, "medium and high: `ladder-reviewer-deep`")
	for _, role := range []string{"explore", "research", "design", "ux", "review"} {
		mustContain(t, "skill", skill, "agent-config delegate "+role+" --runtime opencode")
	}
}

func TestRolePromptsAndOrchestrator(t *testing.T) {
	mustContain(t, "explore", AgentBody(tiers.RoleExplore, tiers.Fast), "CHANGE POINTS:")
	mustContain(t, "research", AgentBody(tiers.RoleResearch, tiers.Fast), "SOURCES:")
	mustContain(t, "review", AgentBody(tiers.RoleReview, tiers.Deep), "VERDICT: approve | changes")
	mustContain(t, "design", AgentBody(tiers.RoleDesign, tiers.Fast), "DESIGN RULES:")
	mustContain(t, "ux", AgentBody(tiers.RoleUX, tiers.Fast), "CLICKS:")
	mustContain(t, "ux", AgentBody(tiers.RoleUX, tiers.Fast), "RECOVERY:")
	for _, role := range tiers.Roles {
		mustContain(t, string(role), AgentBody(role, tiers.Fast), "never delegate further")
	}
	lead := OrchestratorBody(tiers.Pi, testModels)
	mustContain(t, "orchestrator", lead, "Review with a reviewer whose intelligence matches the risk")
	mustContain(t, "orchestrator", lead, `agent-config delegate review --runtime pi --cwd <your worktree> --tier <rung for the risk> "<handoff>"`)
	mustContain(t, "orchestrator", lead, "You are the top-level reviewer")
	mustContain(t, "block", InstructionsBlock(tiers.Codex, 350), "agent-config delegate read|explore|research|design|ux|edit|review --runtime codex")
	mustContain(t, "orchestrator", lead, "`ladder-designer-<rung>`")
	mustContain(t, "orchestrator", lead, "`ladder-user-experience-<rung>`")
}

func TestAgentsKnowTheTeam(t *testing.T) {
	for _, role := range tiers.Roles {
		body := AgentBody(role, tiers.Balanced)
		mustContain(t, string(role), body, "## Team")
		mustContain(t, string(role), body, "HANDOFF: <agent>: <exact question or spec>")
		for _, agent := range []string{
			"ladder-designer-<rung>",
			"ladder-user-experience-<rung>",
			"ladder-orchestrator",
			"planner-<rung>",
			"kaneo-scribe",
			"commit-writer",
		} {
			mustContain(t, string(role), body, "`"+agent+"`")
		}
	}
	mustContain(t, "orchestrator", OrchestratorBody(tiers.Claude, testModels), "## Team")
}
