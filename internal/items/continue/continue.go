// Package continueitem is the continue catalog item: a manual-only action that picks up the
// next Kaneo ticket, or several independent ones in parallel worktrees, and hands reads,
// edits, ticket writes and commit titles to cheap agents. The directory is named continue;
// the package name avoids the Go keyword. Each comment gives its TypeScript source under src/
// in the 0.26.0 CLI; the multi-line texts render from content/continue.
package continueitem

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// ActionCommand is how the user runs a manual action: a slash command, or Codex's explicit
// `$skill` mention (continue.ts actionCommand).
func ActionCommand(rt tiers.Runtime, name string) string {
	if rt == tiers.Codex {
		return "$" + name
	}
	return "/" + name
}

// ContinueCommand is how the user runs the continue action (continue.ts continueCommand).
func ContinueCommand(rt tiers.Runtime) string { return ActionCommand(rt, content.Continue) }

const description = "Continue the next Kaneo ticket, or a ticket ID from a .plans store, move it to in progress, then commit and open the merge request. With `parallel [n]`, work up to n independent tickets in separate worktrees and merge them one by one. With `parallel-wave`, build the next wave of an epic the way a brief works it and explain the result."

// ArgumentHint is the action's argument hint (continue.ts ARGUMENT_HINT).
const ArgumentHint = "[<ID> | parallel [n] | " + content.ParallelWave + "]"

// In parallel-wave mode the brief's phases name these instead of a brief's placeholders
// (continue.ts WAVE_BRANCH, WAVE_REVIEW).
const (
	waveBranch = "<integration branch>"
	waveReview = "the review routing above"
)

// Store queries the single-ticket store flow runs, with `<ID>` and `<session id>` filled in
// (continue.ts TODO_QUERY, IN_PROGRESS_QUERY, MERGED_QUERY, MERGED_STATE).
const (
	todoQuery       = "SELECT w.wave, t.id, t.title FROM waves w JOIN tickets t ON t.id = w.ticket_id WHERE t.status = 'todo' ORDER BY w.wave, t.id"
	inProgressQuery = "SELECT t.id, t.title, s.session_id, s.last_seen_at FROM tickets t LEFT JOIN ticket_sessions s ON s.ticket_id = t.id AND s.ended_at IS NULL WHERE t.status = 'in_progress' ORDER BY t.id"
	mergedQuery     = "SELECT id, pr_url FROM tickets WHERE status = 'in_progress' AND pr_url IS NOT NULL"
	mergedState     = "MERGED"
)

// GHState is the command that reads a PR's state (continue.ts GH_STATE).
const GHState = "gh pr view <pr_url> --json state"

// EpicPRQuery returns the store epics with an epic PR that no run has reported merged yet
// (continue.ts epicPrQuery).
func EpicPRQuery() string {
	return "SELECT id, " + loop.EpicPRURLColumn + " FROM epics WHERE " + loop.EpicPRURLColumn +
		" IS NOT NULL AND " + loop.EpicMergedAtColumn + " IS NULL"
}

type epicCloseData struct {
	Scribe, EpicPRComment, GHState, MergedState, AwaitingHumanMerge, EpicMergeRule string
}

// KaneoEpicCloseStep returns how a Kaneo run closes the epics an epic-branch brief left in
// review: the scribe finds them by their epic PR comment, and a merged epic PR moves its epic
// to Done (continue.ts kaneoEpicCloseStep).
func KaneoEpicCloseStep(scribe string) string {
	return content.MustRender("continue/epic-close.md.tmpl", epicCloseData{
		Scribe: scribe, EpicPRComment: loop.EpicPRComment, GHState: GHState, MergedState: mergedState,
		AwaitingHumanMerge: loop.AwaitingHumanMerge, EpicMergeRule: loop.EpicMergeRule,
	})
}

type storeFlowData struct {
	Cmd, MergedQuery, GHState, MergedState, SetDone, SetInProgress, EpicPRQuery, SetEpicMerged string
	AwaitingHumanMerge, EpicMergeRule, TodoQuery, InProgressQuery, StartSession, PRDelivery    string
	CommitSkill, ParallelWave, PlansDir, StoreWritePrefix                                      string
}

// storeFlow is the single-ticket flow on a plan store, after the shared store rules
// (continue.ts storeFlow).
func storeFlow(cmd string) string {
	return content.MustRender("continue/store-flow.md.tmpl", storeFlowData{
		Cmd: cmd, MergedQuery: mergedQuery, GHState: GHState, MergedState: mergedState,
		SetDone: loop.SetStatus("done"), SetInProgress: loop.SetStatus("in_progress"),
		EpicPRQuery: EpicPRQuery(), SetEpicMerged: loop.SetEpicMerged(),
		AwaitingHumanMerge: loop.AwaitingHumanMerge, EpicMergeRule: loop.EpicMergeRule,
		TodoQuery: todoQuery, InProgressQuery: inProgressQuery, StartSession: loop.StartSession,
		PRDelivery: loop.PRDelivery(), CommitSkill: content.CommitSkill,
		ParallelWave: content.ParallelWave, PlansDir: content.PlansDir,
		StoreWritePrefix: content.StoreWritePrefix,
	})
}

func quote(s string) string { return jsonc.Marshal(jsonc.NewString(s)) }

// ActionFrontmatter is the frontmatter for the file each runtime reads; every one keeps the
// action manual-only (continue.ts actionFrontmatter).
func ActionFrontmatter(rt tiers.Runtime, name, summary, argumentHint string) string {
	desc := quote(summary + " Manual action only, run with " + ActionCommand(rt, name) + ".")
	hint := "argument-hint: " + quote(argumentHint)
	switch rt {
	case tiers.Claude:
		return "---\nname: " + name + "\ndescription: " + desc + "\n" + hint + "\ndisable-model-invocation: true\n---"
	case tiers.Codex:
		// Implicit invocation is turned off in agents/openai.yaml beside this file.
		return "---\nname: " + name + "\ndescription: " + desc + "\n---"
	case tiers.OpenCode:
		return "---\ndescription: " + desc + "\n---"
	case tiers.Pi:
		return "---\ndescription: " + desc + "\n" + hint + "\n---"
	}
	return ""
}

// CodexPolicy keeps an explicit `$continue` working while Codex never picks the skill on its
// own (continue.ts CODEX_POLICY).
const CodexPolicy = "policy:\n  allow_implicit_invocation: false\n"

type markdownData struct {
	Args, Cmd, ParallelWave, Scribe, Deep, Runtime, BriefDir string
	Models                                                   content.Models
	ExploreCall, ResearchCall, ReadCall, EditFastCall        string
	EditBalancedCall, CommitWriterCall, OrchestratorCall     string
	RoutedReview, CommitSkill, KaneoSkill, CloseEpics        string
	StoreHeading, StoreAccess, StoreFlow                     string
	PhasePlan, PhaseReview                                   string
	EpicTitlePrefix, TouchesLine, WaveRule                   string
	WaveBranch, Phases, EpicLine, NoEpicBranch               string
	Epic, Base, EpicBaseResolve, EpicBranchCreate            string
	ModelRouting, EpicClosing                                string
}

// Markdown returns the continue action's text for a runtime, with the model names its agents
// run on and the folder the briefs live in (continue.ts continueMarkdown).
func Markdown(rt tiers.Runtime, models content.Models, briefDir string) string {
	cmd := ContinueCommand(rt)
	args := "Arguments passed to this run: `$ARGUMENTS` (empty means no arguments)."
	if rt == tiers.Codex {
		args = "Arguments passed to this run: the user's message after `" + cmd + "` (none means no arguments)."
	}
	scribe := content.Call(rt, content.Scribe)
	deepAgent := func(role tiers.Role) string {
		return "`" + tiers.AgentName(role, tiers.Deep) + "` (" + models.Deep + ")"
	}
	steps := loop.TicketPhases(waveBranch, waveReview)
	for i, step := range steps {
		steps[i] = "   " + strconv.Itoa(i+1) + ". " + step
	}
	body := content.MustRender("continue/skill.md.tmpl", markdownData{
		Args: args, Cmd: cmd, ParallelWave: content.ParallelWave, Scribe: scribe,
		Deep: deepAgent(tiers.RoleRead), Runtime: string(rt), BriefDir: briefDir, Models: models,
		ExploreCall:      content.Call(rt, tiers.AgentName(tiers.RoleExplore, tiers.Fast)),
		ResearchCall:     content.Call(rt, tiers.AgentName(tiers.RoleResearch, tiers.Fast)),
		ReadCall:         content.Call(rt, "ladder-read-fast"),
		EditFastCall:     content.Call(rt, "ladder-edit-fast"),
		EditBalancedCall: content.Call(rt, "ladder-edit-balanced"),
		CommitWriterCall: content.Call(rt, content.CommitWriter),
		OrchestratorCall: content.Call(rt, tiers.Orchestrator),
		RoutedReview:     loop.RoutedReview, CommitSkill: content.CommitSkill, KaneoSkill: content.KaneoSkill,
		CloseEpics:   KaneoEpicCloseStep(scribe),
		StoreHeading: loop.StoreHeading, StoreAccess: loop.StoreAccess(scribe), StoreFlow: storeFlow(cmd),
		PhasePlan: loop.Phase("plan"), PhaseReview: loop.Phase("review"),
		EpicTitlePrefix: content.EpicTitlePrefix, TouchesLine: content.TouchesLine, WaveRule: content.WaveRule,
		WaveBranch: waveBranch, Phases: strings.Join(steps, "\n"),
		EpicLine: "`" + loop.EpicBranchLine + "`", NoEpicBranch: loop.NoEpicBranch,
		Epic: loop.EpicBranchPlaceholder, Base: loop.BasePlaceholder,
		EpicBaseResolve: loop.EpicBaseResolve, EpicBranchCreate: loop.EpicBranchCreate,
		ModelRouting: loop.ModelRouting(rt, models, waveReview),
		EpicClosing:  loop.EpicClosingStep(deepAgent(tiers.RoleReview)),
	})
	return ActionFrontmatter(rt, content.Continue, description, ArgumentHint) + "\n\n" + body + "\n"
}

// PortableBriefDir is the brief folder as a committed project skill shows it: it names no
// one's state directory (catalog.ts PORTABLE_BRIEF_DIR).
const PortableBriefDir = "${XDG_STATE_HOME:-~/.local/state}/agent-config/briefs"

// BriefDirText is the brief folder as the skill shows it: portable in a project, and under
// the home directory it reads `~/...` (catalog.ts briefDirText).
func BriefDirText(p paths.Paths, project string) string {
	if project != "" {
		return PortableBriefDir
	}
	dir, root := p.BriefsDir(), p.Home()
	// The separator stays "/", as in the TypeScript text.
	if strings.HasPrefix(dir, root+"/") {
		return "~" + dir[len(root):]
	}
	return dir
}

// ActionOps is where each runtime reads a manual-only action: a Claude skill that the model
// never invokes, an OpenCode command, a Codex skill with implicit invocation off, a Pi prompt
// template (catalog.ts actionOps).
func ActionOps(p paths.Paths, rt tiers.Runtime, project, name, text, label string) []manifest.Op {
	base := manifest.Op{Kind: manifest.KindFile, Runtime: rt, Component: "catalog", Label: label + " action"}
	file := func(path, body string) manifest.Op {
		op := base
		op.Path, op.Content = path, body
		return op
	}
	skill := filepath.Join(catalog.LayoutFor(p, rt, project).Skills, name)
	switch rt {
	case tiers.Claude:
		return []manifest.Op{file(filepath.Join(skill, "SKILL.md"), text)}
	case tiers.OpenCode:
		dir := p.OpencodeDir()
		if project != "" {
			dir = filepath.Join(project, ".opencode")
		}
		return []manifest.Op{file(filepath.Join(dir, "commands", name+".md"), text)}
	case tiers.Codex:
		policy := file(filepath.Join(skill, "agents", "openai.yaml"), CodexPolicy)
		policy.Label = label + " action policy (explicit invocation only)"
		return []manifest.Op{file(filepath.Join(skill, "SKILL.md"), text), policy}
	case tiers.Pi:
		dir := p.PiDir()
		if project != "" {
			dir = filepath.Join(project, ".pi")
		}
		return []manifest.Op{file(filepath.Join(dir, "prompts", name+".md"), text)}
	}
	return nil
}

// Ops plans the continue action's files for one entry and runtime (catalog.ts continueOps).
func Ops(ctx catalog.Context, entry config.Entry, rt tiers.Runtime) []manifest.Op {
	tm := ctx.Config.Tiers[rt]
	models := content.Models{
		Fast:     catalog.ModelName(rt, tm, "", tiers.Fast),
		Balanced: catalog.ModelName(rt, tm, tm[tiers.Balanced].Effort, tiers.Balanced),
		Deep:     catalog.ModelName(rt, tm, tm[tiers.Deep].Effort, tiers.Deep),
	}
	text := catalog.Compose(ctx, content.Continue, entry.Project, rt,
		Markdown(rt, models, BriefDirText(ctx.Paths, entry.Project)))
	return ActionOps(ctx.Paths, rt, entry.Project, content.Continue, text, "continue")
}

// Item is the continue catalog item (catalog.ts continueItem).
var Item = catalog.Item{
	ID:          content.Continue,
	Title:       "Continue Kaneo or plan store tickets",
	Description: "manual /continue action that works the next Kaneo ticket, or a ticket ID from a .plans store, (or several in parallel worktrees) end to end, handing reads, edits, ticket writes and commit titles to cheap agents",
	Settings:    []catalog.Setting{},
	Discover:    func(paths.Paths) map[string]string { return map[string]string{} },
	Ops:         Ops,
}

func init() { catalog.Register(Item) }

// Outputs lists every text the item renders from content/continue. Each is a function's
// text, named after its TypeScript function.
func Outputs() []content.Output {
	const kind = content.Kind("text")
	return []content.Output{
		{Kind: kind, Name: "continueMarkdown", Template: "continue/skill.md.tmpl"},
		{Kind: kind, Name: "storeFlow", Template: "continue/store-flow.md.tmpl"},
		{Kind: kind, Name: "kaneoEpicCloseStep", Template: "continue/epic-close.md.tmpl"},
	}
}
