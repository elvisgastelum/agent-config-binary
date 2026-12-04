package brief

import (
	"regexp"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

var testModels = content.Models{Fast: "fast-model", Balanced: "balanced-model", Deep: "deep-model"}

// branchGitCommand is a git command that reads or changes branches; the shared store
// discovery's `git worktree list` is not one.
var branchGitCommand = regexp.MustCompile("`git (?:fetch|merge|branch|checkout|switch|push|pull|ls-remote|rev-parse|remote)\\b")

const storeSection = "## Plan store fallback"

func contains(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("text lacks %q", want)
	}
}

func notContains(t *testing.T, text, want string) {
	t.Helper()
	if strings.Contains(text, want) {
		t.Errorf("text has %q", want)
	}
}

func hasLine(t *testing.T, text, want string) {
	t.Helper()
	for _, l := range strings.Split(text, "\n") {
		if l == want {
			return
		}
	}
	t.Errorf("no line equals %q", want)
}

func before(s, sep string) string { return strings.SplitN(s, sep, 2)[0] }

func after(t *testing.T, s, sep string) string {
	t.Helper()
	_, rest, ok := strings.Cut(s, sep)
	if !ok {
		t.Fatalf("text lacks %q", sep)
	}
	return rest
}

type parts struct{ text, section, steps, q3, template string }

func split(t *testing.T) parts {
	t.Helper()
	text := Markdown(tiers.Claude, testModels, "~/state/briefs")
	p := parts{text: text}
	p.section = before(after(t, text, storeSection), "\n## ")
	p.steps = before(text, "## Brief template")
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "3. **Integration branch**") {
			p.q3 = l
			break
		}
	}
	if p.q3 == "" {
		t.Fatal("no Integration branch question")
	}
	p.template = before(after(t, text, "````markdown\n"), "\n````")
	return p
}

func TestStoreMode(t *testing.T) {
	p := split(t)
	t.Run("resolves Kaneo first, then a store, through the shared module", func(t *testing.T) {
		contains(t, p.text, "or an ID from a plan store")
		contains(t, p.section, loop.StoreAccess("the Agent tool with `subagent_type: \"kaneo-scribe\"`"))
	})
	t.Run("treats a store ticket with no epic as its own root", func(t *testing.T) {
		contains(t, p.section, "A ticket whose `epic_id` is NULL is its own root: the brief's `## Epic` section describes the ticket itself.")
	})
	t.Run("inserts missing stories into the same store under the shared prefix", func(t *testing.T) {
		contains(t, p.section, "insert them into the same store's `tickets` and `blocks`, every write starting with")
		contains(t, p.section, "`"+content.StoreWritePrefix+"`")
		contains(t, p.section, "IDs continue the plan's prefix (after `BCS-9` comes `BCS-10`); each has a non-empty `touches`, its outcome, `done_when` from the diagnosis findings, and a size")
		contains(t, p.section, "`SELECT * FROM waves ORDER BY wave` must then list every open ticket: one missing sits in a dependency cycle, so fix its blocks")
		notContains(t, p.section, ".timeout")
	})
	t.Run("sets the ticket in progress at pick and leaves it there", func(t *testing.T) {
		contains(t, p.template, "`"+loop.SetStatus("in_progress")+"`")
		contains(t, p.template, "`"+loop.StartSession+"`")
		contains(t, p.template, "A store ticket stays in_progress after the merge; a later `/continue` marks it done")
	})
	t.Run("delivers store tickets through the shared PR rules", func(t *testing.T) {
		contains(t, p.template, "   "+strings.ReplaceAll(loop.PRDelivery(), "\n", "\n   "))
	})
	t.Run("keeps the Kaneo brief flow", func(t *testing.T) {
		contains(t, p.text, "Load the `kaneo-work-tracking` skill. Have the scribe resolve")
		contains(t, p.template, "Merge, have the scribe move the ticket to Done")
	})
}

func TestEpicBranch(t *testing.T) {
	p := split(t)
	t.Run("offers the epic branch first, then dev, the default branch and another", func(t *testing.T) {
		epic := strings.Index(p.q3, "the epic branch `<EPIC-ID>/<kebab-epic-title>`")
		dev := strings.Index(p.q3, "/ `dev` /")
		def := strings.Index(p.q3, "the repository's default branch")
		other := strings.Index(p.q3, "another branch")
		if epic < 0 || dev <= epic || def <= dev || other <= def {
			t.Errorf("option order epic=%d dev=%d default=%d other=%d", epic, dev, def, other)
		}
		contains(t, p.q3, "(recommended;")
		contains(t, p.q3, "without its `Epic: ` prefix")
		contains(t, p.q3, "a store epic with no Kaneo ID uses its store ID")
	})
	t.Run("drops the epic branch option for a single ticket", func(t *testing.T) {
		contains(t, p.text, "one ticket in total (no parent epic, or an epic with exactly one ticket)")
		contains(t, p.q3, "then the options are `dev` / the repository's default branch / another branch")
	})
	t.Run("writes the epic branch line in the template", func(t *testing.T) {
		hasLine(t, p.template, "- "+loop.EpicBranchLine+" <epic-branch> off "+loop.EpicBaseRule)
		hasLine(t, p.template, "- Epic branch: <epic-branch> off `dev` when `origin/dev` exists, else the default branch")
		hasLine(t, p.template, "- Epic branch: none")
	})
	t.Run("writes the epic branch merge override in the template", func(t *testing.T) {
		hasLine(t, p.template, "- "+loop.EpicBranchMergeOverride)
		contains(t, p.template, "`git merge origin/<epic-branch>`")
		contains(t, p.template, "`git checkout <epic-branch> && git pull`")
	})
	t.Run("runs no git command in /brief's own steps", func(t *testing.T) {
		if branchGitCommand.MatchString(p.steps) {
			t.Error("steps run a git command")
		}
		if !branchGitCommand.MatchString(p.template) {
			t.Error("template runs no git command")
		}
		contains(t, p.steps, "the new session resolves it, so this step runs no git command")
	})
	t.Run("resolves the base once and keeps the epic branch current", func(t *testing.T) {
		contains(t, p.template, loop.EpicBaseResolve)
		contains(t, p.template, loop.EpicBranchCreate)
		contains(t, p.template, "`<branch>` is the epic branch: Pick branches from it, Deliver opens the PR into it and Risk diffs against it.")
		contains(t, p.template, "After every wave and before the epic PR, the parent merges the base into the epic branch with a plain `git merge origin/<base>` (no rebase, no force-push)")
		contains(t, p.template, "a conflict it cannot resolve with confidence hits the stop rule")
		contains(t, p.template, "A ticket is Done when its PR merged into the epic branch.")
		contains(t, p.template, "The loop moves the epic to Done only after merging the epic PR the user approved in the chat (or seeing it MERGED), never before.")
		if regexp.MustCompile(`git rebase|--force`).MatchString(p.template) {
			t.Error("template rebases or force-pushes")
		}
	})
	t.Run("closes the epic with one PR the human merges", func(t *testing.T) {
		contains(t, p.template, "When the queue is empty and the brief has an epic branch: "+loop.EpicClosingStep("`ladder-reviewer-deep`"))
		contains(t, p.template, "(In Review)")
		contains(t, p.template, loop.EpicPRComment+" <epic-pr-url>")
		contains(t, p.text, "Elsewhere `<epic-branch>`, `<base>` and `<epic-pr-url>` stay as written: the new session fills them in.")
		contains(t, p.template, "`awaiting human merge`")
	})
	t.Run("exempts the epic PR from the cannot-merge stop rule", func(t *testing.T) {
		contains(t, p.template, `The epic PR is exempt from the "a PR cannot merge" rule`)
	})
	t.Run("keeps the integration branch rules", func(t *testing.T) {
		contains(t, p.template, "- Integration branch: `<branch>`. Every ticket branch starts from `origin/<branch>` and every PR merges into it.")
		contains(t, p.template, "from `origin/<branch>`")
		contains(t, p.template, "open the PR into `<branch>`")
		contains(t, p.template, "Move the epic to Done only when every criterion is met")
		contains(t, p.template, "When the queue is empty and the `Epic branch:` line is `none`")
	})
}

func TestFrontmatter(t *testing.T) {
	desc := `"` + description + ` Manual action only, run with /brief."`
	hint := `argument-hint: "<kaneo-epic-or-ticket-url | ticket-code | .plans store ID>"`
	for runtime, want := range map[tiers.Runtime]string{
		tiers.Claude:   "---\nname: brief\ndescription: " + desc + "\n" + hint + "\ndisable-model-invocation: true\n---\n\n## Arguments\n\nArgument: `$ARGUMENTS`.",
		tiers.OpenCode: "---\ndescription: " + desc + "\n---\n\n## Arguments\n\nArgument: `$ARGUMENTS`.",
		tiers.Pi:       "---\ndescription: " + desc + "\n" + hint + "\n---\n\n## Arguments\n\nArgument: `$ARGUMENTS`.",
		tiers.Codex:    "---\nname: brief\ndescription: " + strings.Replace(desc, "/brief", "$brief", 1) + "\n---\n\n## Arguments\n\nArgument: the user's message after `$brief`.",
	} {
		if got := Markdown(runtime, testModels, "d"); !strings.HasPrefix(got, want) {
			t.Errorf("%s: %s", runtime, firstDiff(got[:min(len(got), len(want))], want))
		}
	}
}

func TestGuardMentionedForClaudeOnly(t *testing.T) {
	for _, r := range tiers.Runtimes {
		has := strings.Contains(Markdown(r, testModels, "d"), "The brief guard hook denies")
		if has != (r == tiers.Claude) {
			t.Errorf("%s: guard sentence = %v", r, has)
		}
	}
}

func TestEndsWithOneNewline(t *testing.T) {
	for _, r := range tiers.Runtimes {
		text := Markdown(r, testModels, "d")
		if !strings.HasSuffix(text, "\n````\n") {
			t.Errorf("%s: text does not end with the closing fence and one newline", r)
		}
	}
}

func TestRegistered(t *testing.T) {
	it, ok := catalog.Lookup(content.Brief)
	if !ok || it.ID != Item.ID || it.Title == "" || it.Description == "" {
		t.Errorf("brief is not registered: %+v", it)
	}
}

func TestOutputs(t *testing.T) {
	outs := Outputs()
	if err := content.CheckOutputs("brief", outs); err != nil {
		t.Fatal(err)
	}
	if len(outs) != 1 {
		t.Errorf("got %d outputs, want 1", len(outs))
	}
}
