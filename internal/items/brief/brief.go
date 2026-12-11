// Package brief is the brief catalog item: a manual-only action that diagnoses what a Kaneo
// epic is missing on the deep rung, asks how to run it, and copies a brief that starts with
// /continue, so a fresh session works the whole epic. Each comment gives its TypeScript source
// under src/ in the 0.26.0 CLI; the action's text renders from content/brief.
package brief

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// description is the action's summary in its frontmatter (brief.ts DESCRIPTION).
const description = "Prepare a /continue brief for a Kaneo epic, ticket or bug, or an epic or ticket ID from a .plans store: diagnose what it is missing, ask how to run it, and copy the brief to the clipboard, so a fresh session works the whole epic."

// Hint is the action's argument hint (brief.ts BRIEF_HINT).
const Hint = "<kaneo-epic-or-ticket-url | ticket-code | .plans store ID>"

// FastReviewApproval is the line a user adds under the phase line to let a review run on the
// fast rung (brief.ts FAST_REVIEW_APPROVAL).
const FastReviewApproval = "Fast review: approved by the user"

// GuardHook is the `agi hook` name of the brief guard (brief.ts BRIEF_GUARD_FILE, which the
// TypeScript CLI installs as a script).
const GuardHook = "brief-guard"

// GuardMatcher is the Claude tools the brief guard hook checks: agent handoffs (T3
// delegate_task, t3_thread_launch and create_threads too), clipboard copies, brief writes
// (brief.ts BRIEF_GUARD_MATCHER).
var GuardMatcher = exactToolMatcher(append(
	append(append([]string{"Agent", "Task", "Bash"}, content.WindowsShellTools()...),
		"Write", claudeT3Tool(content.T3DelegateTool)),
	mapTools(content.T3ThreadStartTools(), claudeT3Tool)...))

// claudeT3Tool is Claude's name for a T3 Code tool, as a hook matcher sees it (t3.ts claudeT3Tool).
func claudeT3Tool(tool string) string { return "mcp__" + content.T3Server + "__" + tool }

// exactToolMatcher matches exactly these tool names, anchored (t3.ts exactToolMatcher).
func exactToolMatcher(tools []string) string { return "^(?:" + strings.Join(tools, "|") + ")$" }

func mapTools(tools []string, f func(string) string) []string {
	out := make([]string, len(tools))
	for i, t := range tools {
		out[i] = f(t)
	}
	return out
}

// claudeQuestionTool is Claude's tool for asking the user a question with options.
const claudeQuestionTool = "AskUserQuestion"

// The brief's placeholders, filled in by the brief run that writes it.
const (
	branchPlaceholder = "<branch>"
	reviewPlaceholder = "<review routing>"
)

// singleTicket is when the epic branch is not offered at question 3.
const singleTicket = "one ticket in total (no parent epic, or an epic with exactly one ticket)"

// portableBriefDir is the brief folder as a shell path, for a committed project skill that
// other machines run: it names no one's state directory (catalog.ts PORTABLE_BRIEF_DIR).
const portableBriefDir = "${XDG_STATE_HOME:-~/.local/state}/agent-config/briefs"

// actionCommand is how the user runs a manual action: a slash command, or Codex's explicit
// `$skill` mention (continue.ts actionCommand).
func actionCommand(runtime tiers.Runtime, name string) string {
	if runtime == tiers.Codex {
		return "$" + name
	}
	return "/" + name
}

// jsString is JSON.stringify of a string: no HTML escaping, and U+2028 and U+2029 as is.
func jsString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		panic(err)
	}
	out := strings.TrimSuffix(b.String(), "\n")
	out = strings.ReplaceAll(out, `\u2028`, "\u2028")
	return strings.ReplaceAll(out, `\u2029`, "\u2029")
}

// actionFrontmatter is the frontmatter of the file each runtime reads; every one keeps the
// action manual-only (continue.ts actionFrontmatter).
func actionFrontmatter(runtime tiers.Runtime, name, summary, argumentHint string) string {
	desc := jsString(summary + " Manual action only, run with " + actionCommand(runtime, name) + ".")
	hint := "argument-hint: " + jsString(argumentHint)
	switch runtime {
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

// codexPolicy turns implicit invocation off: an explicit `$brief` still works; Codex never
// picks the skill on its own (continue.ts CODEX_POLICY).
const codexPolicy = "policy:\n  allow_implicit_invocation: false\n"

type markdownData struct {
	Frontmatter, Args, Ask, Guard, CallName, BriefDir string
	Models                                            content.Models
	Cont, DeepRead, FastRead                          string
	DeepReviewer, FastReviewer, BalancedReviewer      string
	Routed, FastReviewApproval                        string
	StoreHeading, StoreAccess, StoreWritePrefix       string
	KaneoSkill, CommitSkill, EpicTitlePrefix          string
	SingleTicket, EpicBaseRule                        string
	PhaseLine, DiagnoseLine, PlanLine, ReviewLine     string
	EpicLine, Epic, Base, EpicPRURLPlaceholder        string
	EpicBranchItem, NoEpicBranchItem, NoEpicBranch    string
	EpicBaseResolve, EpicBranchCreate                 string
	EpicBranchMergeOverride, EpicClosing              string
	SetInProgress, StartSession, PRDelivery           string
	Phases, ModelRouting                              string
	Deliver, DeliverNext                              int
}

// Markdown is the action's text for a runtime, the models it names for each rung and the folder
// the brief is written to (brief.ts briefMarkdown).
func Markdown(runtime tiers.Runtime, models content.Models, briefDir string) string {
	cmd := actionCommand(runtime, content.Brief)
	args := "Argument: `$ARGUMENTS`."
	if runtime == tiers.Codex {
		args = "Argument: the user's message after `" + cmd + "`."
	}
	ask := "in one message with numbered options"
	guard := ""
	if runtime == tiers.Claude {
		ask = "with the " + claudeQuestionTool + " tool"
		guard = " The brief guard hook denies a `diagnose`, `plan` or `risk` handoff off the deep rung, a review on fast without the user's approval, an incomplete brief, and a clipboard copy of a brief that is missing, incomplete or not in a command of its own."
	}
	steps := loop.TicketPhases(branchPlaceholder, reviewPlaceholder)
	numbered := make([]string, len(steps))
	for i, step := range steps {
		numbered[i] = strconv.Itoa(i+2) + ". " + step
	}
	// Pick is step 1, the phases follow, then Deliver and Next.
	deliver := len(steps) + 2
	epic := loop.EpicBranchPlaceholder
	return content.MustRender("brief/brief.md.tmpl", markdownData{
		Frontmatter:             actionFrontmatter(runtime, content.Brief, description, Hint),
		Args:                    args,
		Ask:                     ask,
		Guard:                   guard,
		CallName:                content.Call(runtime, "<name>"),
		BriefDir:                briefDir,
		Models:                  models,
		Cont:                    actionCommand(runtime, content.Continue),
		DeepRead:                tiers.AgentName("read", tiers.Deep),
		FastRead:                tiers.AgentName("read", tiers.Fast),
		DeepReviewer:            tiers.AgentName("review", tiers.Deep),
		FastReviewer:            tiers.AgentName("review", tiers.Fast),
		BalancedReviewer:        tiers.AgentName("review", tiers.Balanced),
		Routed:                  loop.RoutedReview,
		FastReviewApproval:      FastReviewApproval,
		StoreHeading:            loop.StoreHeading,
		StoreAccess:             loop.StoreAccess(content.Call(runtime, content.Scribe)),
		StoreWritePrefix:        content.StoreWritePrefix,
		KaneoSkill:              content.KaneoSkill,
		CommitSkill:             content.CommitSkill,
		EpicTitlePrefix:         content.EpicTitlePrefix,
		SingleTicket:            singleTicket,
		EpicBaseRule:            loop.EpicBaseRule,
		PhaseLine:               loop.Phase("<phase>"),
		DiagnoseLine:            loop.Phase("diagnose"),
		PlanLine:                loop.Phase("plan"),
		ReviewLine:              loop.Phase("review"),
		EpicLine:                "`" + loop.EpicBranchLine + "`",
		Epic:                    epic,
		Base:                    loop.BasePlaceholder,
		EpicPRURLPlaceholder:    loop.EpicPRURLPlaceholder,
		EpicBranchItem:          "- " + loop.EpicBranchLine + " " + epic + " off " + loop.EpicBaseRule,
		NoEpicBranchItem:        "- " + loop.EpicBranchLine + " " + loop.NoEpicBranch,
		NoEpicBranch:            loop.NoEpicBranch,
		EpicBaseResolve:         loop.EpicBaseResolve,
		EpicBranchCreate:        loop.EpicBranchCreate,
		EpicBranchMergeOverride: loop.EpicBranchMergeOverride,
		EpicClosing:             loop.EpicClosingStep("`" + tiers.AgentName("review", tiers.Deep) + "`"),
		SetInProgress:           loop.SetStatus("in_progress"),
		StartSession:            loop.StartSession,
		PRDelivery:              "   " + strings.ReplaceAll(loop.PRDelivery(), "\n", "\n   "),
		Phases:                  strings.Join(numbered, "\n"),
		ModelRouting:            loop.ModelRouting(runtime, models, reviewPlaceholder),
		Deliver:                 deliver,
		DeliverNext:             deliver + 1,
	})
}

// Outputs lists the text the brief renders from content/brief.
func Outputs() []content.Output {
	return []content.Output{{Kind: content.Kind("text"), Name: "briefMarkdown", Template: "brief/brief.md.tmpl"}}
}

// briefDirText is the brief folder as the skill shows it: portable in a project, and under the
// home directory it reads `~/...` (catalog.ts briefDirText).
func briefDirText(ctx catalog.Context, project string) string {
	if project != "" {
		return portableBriefDir
	}
	dir, root := ctx.Paths.BriefsDir(), ctx.Paths.Home()
	if strings.HasPrefix(dir, root+"/") {
		return "~" + dir[len(root):]
	}
	return dir
}

// actionOps is where each runtime reads a manual-only action: a Claude skill that the model
// never invokes, an OpenCode command, a Codex skill with implicit invocation off, a Pi prompt
// template (catalog.ts actionOps).
func actionOps(ctx catalog.Context, runtime tiers.Runtime, project, name, text, label string) []manifest.Op {
	op := func(path, body, label string) manifest.Op {
		return manifest.Op{Kind: manifest.KindFile, Runtime: runtime, Component: "catalog", Path: path, Label: label, Content: body}
	}
	label += " action"
	skill := filepath.Join(catalog.LayoutFor(ctx.Paths, runtime, project).Skills, name)
	switch runtime {
	case tiers.Claude:
		return []manifest.Op{op(filepath.Join(skill, "SKILL.md"), text, label)}
	case tiers.OpenCode:
		dir := ctx.Paths.OpencodeDir()
		if project != "" {
			dir = filepath.Join(project, ".opencode")
		}
		return []manifest.Op{op(filepath.Join(dir, "commands", name+".md"), text, label)}
	case tiers.Codex:
		return []manifest.Op{
			op(filepath.Join(skill, "SKILL.md"), text, label),
			op(filepath.Join(skill, "agents", "openai.yaml"), codexPolicy, label+" policy (explicit invocation only)"),
		}
	case tiers.Pi:
		dir := ctx.Paths.PiDir()
		if project != "" {
			dir = filepath.Join(project, ".pi")
		}
		return []manifest.Op{op(filepath.Join(dir, "prompts", name+".md"), text, label)}
	}
	return nil
}

// Ops plans the brief's edits for one entry and runtime (catalog.ts briefOps). Claude also gets
// the guard hook that keeps phase rungs and the brief structure honest; it runs `agi hook
// brief-guard`, so no script is installed.
func Ops(ctx catalog.Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op {
	tm := ctx.Config.Tiers[runtime]
	models := content.Models{
		Fast:     catalog.ModelName(runtime, tm, "", ""),
		Balanced: catalog.ModelName(runtime, tm, tm[tiers.Balanced].Effort, tiers.Balanced),
		Deep:     catalog.ModelName(runtime, tm, tm[tiers.Deep].Effort, tiers.Deep),
	}
	text := catalog.Compose(ctx, content.Brief, entry.Project, runtime, Markdown(runtime, models, briefDirText(ctx, entry.Project)))
	ops := actionOps(ctx, runtime, entry.Project, content.Brief, text, "brief")
	if runtime == tiers.Claude && hookcmd.Implemented(GuardHook) {
		scope, dir := hookcmd.ScopeUser, ctx.Paths.ClaudeDir()
		if entry.Project != "" {
			scope, dir = hookcmd.ScopeProject, filepath.Join(entry.Project, ".claude")
		}
		hook := hookcmd.Hook{
			Runtime:   tiers.Claude,
			Component: "catalog",
			Settings:  filepath.Join(dir, "settings.json"),
			Event:     "PreToolUse",
			Matcher:   GuardMatcher,
			Name:      GuardHook,
			Scope:     scope,
		}.Op(ctx.Paths)
		hook.Label = "PreToolUse hook (" + GuardMatcher + ") brief guard"
		ops = append(ops, hook)
	}
	return ops
}

// Item is the brief catalog item (catalog.ts briefItem).
var Item = catalog.Item{
	ID:          content.Brief,
	Title:       "Brief a Kaneo epic or plan store ticket for a fresh session",
	Description: "manual /brief action that diagnoses what a Kaneo epic, or a ticket ID from a .plans store, is missing on the deep rung, asks how to run it and copies a /continue brief that works the whole epic in a fresh session, with risk-routed reviews and a Claude guard hook",
	Ops:         Ops,
}

func init() { catalog.Register(Item) }
