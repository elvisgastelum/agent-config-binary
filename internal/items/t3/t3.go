// Package t3 is the t3-code-integration catalog item: it routes the flows through the T3 Code
// MCP server when a session runs inside T3 Code, and changes nothing anywhere else. It ports
// t3.ts and the t3 parts of catalog.ts (the item and its composer) of the 0.26.0 CLI; the
// multi-line texts render from content/t3.
package t3

import (
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/items/planning"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func init() {
	catalog.Register(Item)
	catalog.RegisterComposer(Composer)
}

// ID is the catalog item's ID (t3.ts T3_ITEM).
const ID = "t3-code-integration"

// Skill is the skill the item installs, loaded inside T3 Code before delegating or
// coordinating (t3.ts T3_SKILL).
const Skill = "t3-code"

// QuestionTools is each runtime's tool for asking the user a question with selectable options;
// an empty name means it has none (t3.ts QUESTION_TOOLS).
var QuestionTools = map[tiers.Runtime]string{
	tiers.Claude:   "AskUserQuestion",
	tiers.OpenCode: "question",
	tiers.Codex:    "request_user_input",
	tiers.Pi:       "",
}

// Models holds the raw model ID per rung, as delegate_task takes them in target.model; empty
// means inherit (t3.ts T3Models).
type Models struct{ Fast, Balanced, Deep string }

func code(text string) string { return "`" + text + "`" }

// VisualRule is the rule for showing coordination visually (t3.ts VISUAL_RULE).
var VisualRule = "When coordination has several parts (waves, dependencies, parallel tickets, merge order, a status board), show it as a diagram or table: check the page with " +
	code("html_preview") + ", then show it with " + code("html_render") + ", and keep a one-line text summary beside it."

var relayRule = "A child that asks a question waits for an answer: read it with " + code("t3_pending_request") +
	" (" + code("list") + ", then " + code("read") + "), ask the user with the question tool, and answer it with " + code("respond") + "."

func rungModel(model string) string {
	if model == "" {
		return "the session model"
	}
	return code(model)
}

// QuestionRule is how a run asks the user: the runtime's question tool with options, never
// plain text when one exists (t3.ts questionRule).
func QuestionRule(rt tiers.Runtime) string {
	how := "the runtime's question tool when it has one (otherwise one message with numbered options)"
	if tool := QuestionTools[rt]; tool != "" {
		how = "the " + code(tool) + " tool"
	}
	return "Ask every question with " + how + ": selectable options, the recommended one first and labelled so, multi-select when the choices combine, and a short description per option. Never ask in plain text when a question tool exists."
}

func questionLines(runtimes []tiers.Runtime) string {
	parts := make([]string, len(runtimes))
	for i, r := range runtimes {
		tool := "numbered options when it has no question tool"
		if t := QuestionTools[r]; t != "" {
			tool = code(t)
		}
		parts[i] = tiers.RuntimeLabels[r] + ": " + tool
	}
	return strings.Join(parts, "; ")
}

type data struct {
	Heading, Gate, Skill, Server, Claude   string
	Question, Visual, Relay, QuestionLines string
	StartSession, Fast, Balanced, Deep     string
}

func base() data {
	return data{
		Heading: content.T3SectionHeading, Gate: content.T3Gate, Skill: Skill, Server: content.T3Server,
		Claude: tiers.RuntimeLabels[tiers.Claude], Visual: VisualRule, Relay: relayRule,
		StartSession: loop.StartSession,
	}
}

func render(name string, d data) string { return content.MustRender("t3/"+name+".md.tmpl", d) }

// InstructionsBlock returns the always-on block. Runtimes that share one instructions file
// (AGENTS.md in a project) get one block naming each runtime's question tool, so its text does
// not depend on which runtime planned it (t3.ts t3InstructionsBlock).
func InstructionsBlock(runtimes []tiers.Runtime) string {
	d := base()
	d.QuestionLines = questionLines(runtimes)
	return render("block", d)
}

// SkillMarkdown returns the skill: how each flow step maps onto T3 Code's tools (t3.ts
// t3SkillMarkdown).
func SkillMarkdown(rt tiers.Runtime, m Models) string {
	d := base()
	d.Question = QuestionRule(rt)
	d.Fast, d.Balanced, d.Deep = rungModel(m.Fast), rungModel(m.Balanced), rungModel(m.Deep)
	return render("skill", d) + "\n"
}

// ContinueSection is the T3 lines the /continue action renders (t3.ts t3ContinueSection).
func ContinueSection(rt tiers.Runtime, m Models) string {
	d := base()
	d.Question = QuestionRule(rt)
	d.Deep = rungModel(m.Deep)
	return render("continue", d)
}

// BriefSection is the T3 lines the /brief action renders (t3.ts t3BriefSection).
func BriefSection(rt tiers.Runtime) string {
	d := base()
	d.Question = QuestionRule(rt)
	return render("brief", d)
}

// KaneoSection is the T3 lines the kaneo skill renders (t3.ts t3KaneoSection).
func KaneoSection() string { return render("kaneo", base()) }

// PlanningSection is the T3 lines the /planning action renders. Planning stays planning: the
// planning guard denies T3 tools that start work elsewhere (t3.ts t3PlanningSection).
func PlanningSection(rt tiers.Runtime) string {
	d := base()
	d.Question = QuestionRule(rt)
	return render("planning", d)
}

// Outputs lists every text the t3 item renders from content/t3.
func Outputs() []content.Output {
	return []content.Output{
		{Kind: content.KindSkill, Name: Skill, Template: "t3/skill.md.tmpl"},
		{Kind: content.KindBlock, Name: ID, Template: "t3/block.md.tmpl"},
		{Kind: content.KindBlock, Name: content.Continue + "-section", Template: "t3/continue.md.tmpl"},
		{Kind: content.KindBlock, Name: content.Brief + "-section", Template: "t3/brief.md.tmpl"},
		{Kind: content.KindBlock, Name: content.KaneoItem + "-section", Template: "t3/kaneo.md.tmpl"},
		{Kind: content.KindBlock, Name: planning.Planning + "-section", Template: "t3/planning.md.tmpl"},
	}
}

// Item is the t3-code-integration catalog item (catalog.ts t3Code).
var Item = catalog.Item{
	ID:          ID,
	Title:       "T3 Code integration",
	Description: "routes agents, background work, worktrees, questions, visuals and thread-to-thread work through the T3 Code MCP tools when a session runs inside T3 Code, and changes nothing outside it: a t3-code skill, an always-on instructions block, and T3 Code lines in the /continue, /brief and /planning actions and the kaneo skill installed at the same scope",
	Ops:         ops,
}

func models(tm tiers.TierMap) Models {
	return Models{Fast: tm[tiers.Fast].Model, Balanced: tm[tiers.Balanced].Model, Deep: tm[tiers.Deep].Model}
}

func ops(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
	where := catalog.LayoutFor(ctx.Paths, runtime, entry.Project)
	// Runtimes that share this file (AGENTS.md in a project) get one block naming them all.
	var sharing []tiers.Runtime
	for _, r := range entry.Runtimes {
		if catalog.LayoutFor(ctx.Paths, r, entry.Project).Instructions == where.Instructions {
			sharing = append(sharing, r)
		}
	}
	return []manifest.Op{
		{
			Kind:      manifest.KindFile,
			Runtime:   runtime,
			Component: "catalog",
			Path:      filepath.Join(where.Skills, Skill, "SKILL.md"),
			Content:   SkillMarkdown(runtime, models(ctx.Config.Tiers[runtime])),
			Label:     "t3 code skill " + Skill,
		},
		{
			Kind:      manifest.KindBlock,
			Runtime:   runtime,
			Component: "catalog",
			Path:      where.Instructions,
			Content:   InstructionsBlock(sharing),
			Markers:   manifest.Markers{catalog.BlockMarkers(ID, false)},
			Label:     "t3 code instructions block",
		},
	}
}

// Composer adds the T3 Code lines to the actions and the kaneo skill installed at the same
// scope (catalog.ts T3_COMPOSED_ITEMS and the T3 case of the composers).
var Composer = catalog.Composer{
	Item:    ID,
	Targets: []string{content.Continue, content.Brief, planning.Planning, content.KaneoItem},
	Section: func(ctx catalog.Context, _ config.Entry, target string, rt tiers.Runtime) (string, bool) {
		switch target {
		case content.Continue:
			return ContinueSection(rt, models(ctx.Config.Tiers[rt])), true
		case content.Brief:
			return BriefSection(rt), true
		case planning.Planning:
			return PlanningSection(rt), true
		case content.KaneoItem:
			return KaneoSection(), true
		}
		return "", false
	},
}
