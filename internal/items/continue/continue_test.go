package continueitem

import (
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

var testModels = content.Models{Fast: "fast-model", Balanced: "balanced-model", Deep: "deep-model"}

const (
	testBriefDir = "~/state/briefs"
	scribeCall   = "the Agent tool with `subagent_type: \"kaneo-scribe\"`"
	kaneoPick    = "for the project's open epics"
)

func wantContains(t *testing.T, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("text lacks %q", want)
	}
}

func wantNotContains(t *testing.T, text, unwanted string) {
	t.Helper()
	if strings.Contains(text, unwanted) {
		t.Errorf("text has %q", unwanted)
	}
}

// afterMarker returns the text after the first marker, failing when it is absent.
func afterMarker(t *testing.T, text, marker string) string {
	t.Helper()
	parts := strings.SplitN(text, marker, 2)
	if len(parts) < 2 {
		t.Fatalf("no %q in text", marker)
	}
	return parts[1]
}

func waveSection(t *testing.T, text string) string {
	t.Helper()
	return afterMarker(t, text, "## Parallel-wave mode")
}

func storeSection(t *testing.T, text string) string {
	t.Helper()
	return strings.SplitN(afterMarker(t, text, "## Plan store fallback"), "\n## ", 2)[0]
}

func TestContinueMarkdown(t *testing.T) {
	t.Run("accepts parallel-wave as a mode and keeps every other argument invalid", func(t *testing.T) {
		text := Markdown(tiers.Claude, testModels, testBriefDir)
		wantContains(t, text, "| `/continue "+content.ParallelWave+"` | Parallel wave | The size of the epic's next wave |")
		wantContains(t, text, "or `"+content.ParallelWave+"`, stop and say the argument is invalid")
		wantContains(t, text, "argument-hint: \"[<ID> | parallel [n] | "+content.ParallelWave+"]\"")
	})

	t.Run("builds the wave with the brief phases, routing and brief", func(t *testing.T) {
		sec := waveSection(t, Markdown(tiers.Claude, testModels, testBriefDir))
		wantContains(t, sec, content.WaveRule)
		wantContains(t, sec, loop.RoutedReview)
		wantContains(t, sec, "`"+testBriefDir+"/<EPIC-ID>.md`")
		for _, step := range loop.TicketPhases("<integration branch>", "the review routing above") {
			wantContains(t, sec, step)
		}
		wantContains(t, sec, "`ladder-read-deep` (deep-model)")
		wantContains(t, sec, "--runtime claude --tier <rung>")
	})

	t.Run("asks which epic only when several can start, and falls back to the recommendation", func(t *testing.T) {
		sec := waveSection(t, Markdown(tiers.Claude, testModels, testBriefDir))
		wantContains(t, sec, "Several can start in any order: ask the user which one")
		wantContains(t, sec, "or the run cannot ask, take the recommendation and say so")
	})

	t.Run("names the rerun in each runtime's form", func(t *testing.T) {
		codex := waveSection(t, Markdown(tiers.Codex, testModels, testBriefDir))
		wantContains(t, codex, "`$continue "+content.ParallelWave+"` builds it")
		pi := waveSection(t, Markdown(tiers.Pi, testModels, testBriefDir))
		wantContains(t, pi, "`/continue "+content.ParallelWave+"` builds it")
	})
}

func TestContinueMarkdownStoreMode(t *testing.T) {
	text := Markdown(tiers.Claude, testModels, testBriefDir)
	sec := storeSection(t, text)

	t.Run("accepts a ticket ID and takes the store wording from the shared module", func(t *testing.T) {
		wantContains(t, text, "| `/continue <ID>` | Single, that ticket | 1 |")
		wantContains(t, sec, loop.StoreAccess(scribeCall))
	})

	t.Run("picks todo tickets from the waves view and sets them in progress", func(t *testing.T) {
		wantContains(t, sec, "SELECT w.wave, t.id, t.title FROM waves w JOIN tickets t ON t.id = w.ticket_id WHERE t.status = 'todo' ORDER BY w.wave, t.id")
		wantContains(t, sec, "`"+content.StoreWritePrefix+" UPDATE tickets SET status = 'in_progress' WHERE id = '<ID>';`")
	})

	t.Run("lists in-progress tickets with their non-ended sessions and lets the user decide", func(t *testing.T) {
		wantContains(t, sec, "SELECT t.id, t.title, s.session_id, s.last_seen_at FROM tickets t LEFT JOIN ticket_sessions s ON s.ticket_id = t.id AND s.ended_at IS NULL WHERE t.status = 'in_progress' ORDER BY t.id")
		wantContains(t, sec, "No timer decides it: the user decides whether to take one over")
	})

	t.Run("appends a session row when taking a ticket, and keeps the earlier rows", func(t *testing.T) {
		wantContains(t, sec, "INSERT INTO ticket_sessions (ticket_id, session_id, started_at, last_seen_at) VALUES ('<ID>', '<session id>', datetime('now'), datetime('now'));")
		wantContains(t, sec, "Taking over an in_progress ticket appends a new row")
		wantContains(t, sec, "updates `last_seen_at` on each of its store writes")
		wantContains(t, sec, "sets `ended_at` when the PR is opened, it stops or it fails")
		wantContains(t, sec, "Ended sessions never count as active")
	})

	t.Run("marks merged PRs done at pick, or prints the manual update without gh", func(t *testing.T) {
		wantContains(t, sec, "each in_progress ticket with a `pr_url`: run `gh pr view <pr_url> --json state`; when its state is `MERGED`")
		wantContains(t, sec, "`"+content.StoreWritePrefix+" UPDATE tickets SET status = 'done' WHERE id = '<ID>';`")
		wantContains(t, sec, "Without `gh`, print that UPDATE line for the user to run")
	})

	t.Run("leaves the ticket in progress after a single run and delivers through the PR rules", func(t *testing.T) {
		wantContains(t, sec, "A single run leaves the ticket in_progress")
		wantContains(t, sec, loop.PRDelivery())
		wantNotContains(t, sec, ".timeout")
	})

	t.Run("keeps the Kaneo single-ticket flow", func(t *testing.T) {
		wantContains(t, text, "Have the scribe move it to In Progress.")
		wantContains(t, text, "Have the scribe comment the PR URL on the ticket.")
	})
}

func TestContinueMarkdownParallelModesOnStore(t *testing.T) {
	text := Markdown(tiers.Claude, testModels, testBriefDir)
	parallel := strings.SplitN(afterMarker(t, text, "### Parallel modes on a store"), "\n## ", 2)[0]

	t.Run("the parent passes the main checkout's absolute store path to every orchestrator", func(t *testing.T) {
		wantContains(t, parallel, "The parent resolves the main checkout's store to its absolute path and passes that path to every orchestrator")
	})

	t.Run("each orchestrator writes the store itself and owns its session row", func(t *testing.T) {
		wantContains(t, parallel, "writes that path directly, every write starting with `"+content.StoreWritePrefix+"`")
		wantContains(t, parallel, "inserts its own `ticket_sessions` row when it starts")
		wantContains(t, parallel, "updates its `last_seen_at` on each of its writes")
		wantContains(t, parallel, "writes the PR URL to `tickets.pr_url` after opening the PR, and sets its `ended_at` when the PR is opened, it stops or it fails")
		wantContains(t, parallel, "The parent never writes `pr_url` or `ended_at`")
	})

	t.Run("takes the next wave of todo tickets from the waves view and the epic by its id", func(t *testing.T) {
		wantContains(t, parallel, "`SELECT * FROM waves ORDER BY wave`")
		wantContains(t, parallel, "keeping only tickets whose status is `todo`")
		wantContains(t, parallel, "picks a store epic by `epics.id`")
		wantContains(t, parallel, "Two tickets whose `touches` overlap never share a wave")
	})

	t.Run("the parent sets the ticket done after merge in both parallel modes", func(t *testing.T) {
		wantContains(t, parallel, "In both parallel modes, after a PR merges, the parent runs `"+content.StoreWritePrefix+" UPDATE tickets SET status = 'done' WHERE id = '<ID>';`")
		wantNotContains(t, parallel, ".timeout")
	})

	t.Run("keeps the Kaneo parallel flow", func(t *testing.T) {
		wantContains(t, text, "Have the scribe move the Kaneo ticket to Done.")
		wantContains(t, text, "comments the PR URL on its Kaneo ticket;")
	})
}

func TestContinueMarkdownParallelWaveEpicBranch(t *testing.T) {
	text := Markdown(tiers.Claude, testModels, testBriefDir)
	sec := waveSection(t, text)

	t.Run("reads the brief's epic branch line and makes it the wave branch", func(t *testing.T) {
		wantContains(t, sec, "- When the brief has a `"+loop.EpicBranchLine+"` line that is not `"+loop.NoEpicBranch+"`, the integration branch (`<integration branch>` above) is the epic branch it names, `<epic-branch>`, and `<base>` is read from the line the same way /brief's loop reads it:")
	})

	t.Run("resolves the base once per run with the shared rule", func(t *testing.T) {
		wantContains(t, sec, "  - "+loop.EpicBaseResolve)
		wantContains(t, sec, loop.EpicBaseRule)
	})

	t.Run("creates the epic branch before the first worktree and uses it in every parallel step", func(t *testing.T) {
		wantContains(t, sec, "  - "+loop.EpicBranchCreate)
		wantContains(t, sec, "  - In place of `origin/<default-branch>`: parallel mode step 2.1 takes `origin/<epic-branch>` as the base, step 2.4 runs `git worktree add -b <branch> <path> origin/<epic-branch>`, and merge loop step 4.2 runs `git merge origin/<epic-branch>`.")
		wantContains(t, sec, "  - A wave of one story runs the single-ticket flow with its branch cut from `origin/<epic-branch>` instead of the default branch and its PR opened into `<epic-branch>`.")
		wantContains(t, sec, "  - Cleanup step 5.2 runs `git checkout <epic-branch> && git pull`, so the epic branch stays checked out.")
	})

	t.Run("merges the base into the epic branch after the wave", func(t *testing.T) {
		wantContains(t, sec, "  - After the wave's cleanup, in the main checkout on `<epic-branch>`, the parent merges the base with a plain `git merge origin/<base>` (no rebase, no force-push) and pushes it; a conflict it cannot resolve with confidence stops the run and is reported, as the merge loop's stop rule says.")
	})

	t.Run("never moves the epic to Done on an epic branch, and keeps the rule without one", func(t *testing.T) {
		wantContains(t, sec, "and have the scribe move the epic to Done only when every criterion is met.")
		wantContains(t, sec, "With an epic branch (a `"+loop.EpicBranchLine+"` line that is not `"+loop.NoEpicBranch+"`), no wave moves the epic to Done, the last one included: the epic still has to merge its epic branch into the base.")
	})

	t.Run("keeps the single and parallel mode steps and the no-brief fallback", func(t *testing.T) {
		for _, line := range []string{
			"3. `git fetch origin` and create the branch `<IDENTIFIER>/<short-kebab-description>` (e.g. `FEX-2/some-feature-getting-done`) from the up-to-date default branch.",
			"1. `git fetch origin` and use the up-to-date default branch as the base.",
			"4. `git worktree add -b <branch> <path> origin/<default-branch>`",
			"2. In that ticket's worktree, merge the latest default branch into its branch: `git merge origin/<default-branch>`.",
			"Without one, the integration branch is `dev` when `origin/dev` exists and the default branch otherwise",
		} {
			wantContains(t, text, line)
		}
	})
}

func TestContinueMarkdownWithoutBrief(t *testing.T) {
	t.Run("keeps parallel mode on the default branch without a brief", func(t *testing.T) {
		text := Markdown(tiers.Claude, testModels, testBriefDir)
		for _, line := range []string{
			"1. `git fetch origin` and use the up-to-date default branch as the base.",
			"4. `git worktree add -b <branch> <path> origin/<default-branch>`",
			"2. In that ticket's worktree, merge the latest default branch into its branch: `git merge origin/<default-branch>`.",
			"2. Update the main checkout: `git checkout <default-branch> && git pull`.",
		} {
			wantContains(t, text, line)
		}
		wantNotContains(t, text, loop.EpicBranchMergeOverride)
	})
}

func TestContinueMarkdownClosesEpicBranchEpic(t *testing.T) {
	text := Markdown(tiers.Claude, testModels, testBriefDir)

	t.Run("runs the shared closing step after the last wave of an epic-branch brief", func(t *testing.T) {
		sec := waveSection(t, text)
		closing := loop.EpicClosingStep("`ladder-reviewer-deep` (deep-model)")
		wantContains(t, sec, closing)
		if strings.Index(sec, closing) <= strings.Index(sec, "**What is next**") {
			t.Error("closing step does not come after **What is next**")
		}
		wantContains(t, closing, loop.EpicMergeRule)
		wantContains(t, sec, closing+" In this mode, the missing work is added to the epic as open stories (through the scribe on Kaneo, as todo tickets with that `epic_id` in a store) and the run stops; the next `/continue "+content.ParallelWave+"` builds them.")
	})

	t.Run("checks store epic PRs in store flow step 3 and reports them merged or awaiting", func(t *testing.T) {
		storeSec := storeSection(t, text)
		step3 := strings.SplitN(afterMarker(t, storeSec, "3. **Close merged tickets.**"), "\n4. ", 2)[0]
		query := "SELECT id, " + loop.EpicPRURLColumn + " FROM epics WHERE " + loop.EpicPRURLColumn + " IS NOT NULL AND " + loop.EpicMergedAtColumn + " IS NULL"
		if got := EpicPRQuery(); got != query {
			t.Errorf("EpicPRQuery() = %q, want %q", got, query)
		}
		wantContains(t, step3, "run `"+query+"`")
		wantContains(t, step3, "for each epic with a PR URL, run `"+GHState+"` on that URL")
		wantContains(t, step3, "when its state is `MERGED`, report the epic `merged`, whatever the status of its tickets")
		wantContains(t, step3, "and run `"+loop.SetEpicMerged()+"` so no later run lists it again")
		wantContains(t, step3, "otherwise report it `"+loop.AwaitingHumanMerge+"`")
		wantContains(t, step3, "Without `gh`, print that command for the user to run instead.")
		wantContains(t, step3, "An epic without a PR URL, or one already marked merged, is not reported.")
		wantContains(t, step3, loop.EpicMergeRule)
		if n := strings.Count(text, "epics WHERE"); n != 1 {
			t.Errorf("text has %d %q clauses, want 1", n, "epics WHERE")
		}
	})

	t.Run("keeps the existing ticket close step", func(t *testing.T) {
		wantContains(t, storeSection(t, text), "3. **Close merged tickets.** Run `SELECT id, pr_url FROM tickets WHERE status = 'in_progress' AND pr_url IS NOT NULL`, then for each in_progress ticket with a `pr_url`: run `gh pr view <pr_url> --json state`; when its state is `MERGED`, run `")
	})

	t.Run("the Kaneo epic close step reads the epic PR comment, checks it and moves merged epics to Done", func(t *testing.T) {
		closeStep := KaneoEpicCloseStep(scribeCall)
		wantContains(t, closeStep, "`"+loop.EpicPRComment+" <url>`")
		wantContains(t, closeStep, "run `"+GHState+"` on its URL")
		wantContains(t, closeStep, "when its state is `MERGED`, have the scribe move the epic to Done")
		wantContains(t, closeStep, "otherwise it stays in its column with the status `"+loop.AwaitingHumanMerge+"`")
		wantContains(t, closeStep, "Without `gh`, print that command for the user to run")
		wantContains(t, closeStep, "When the user approves an epic PR in the chat, merge it, then have the scribe move the epic to Done.")
		wantContains(t, closeStep, loop.EpicMergeRule)
		wantContains(t, closeStep, "An epic without that comment is left as it is.")
		wantContains(t, closeStep, "or In Progress when the project has no review column")
		wantContains(t, closeStep, "Run it once per run: skip it when this run already did.")
	})

	t.Run("renders the Kaneo epic close step before the single-ticket pick", func(t *testing.T) {
		closeStep := KaneoEpicCloseStep(scribeCall)
		flow := strings.SplitN(afterMarker(t, text, "## Single-ticket flow"), "\n## ", 2)[0]
		pick := strings.Index(flow, "(To Do / Backlog) in priority order with their blocking relations")
		idx := strings.Index(flow, closeStep)
		if idx < 0 || idx >= pick {
			t.Errorf("close step at %d, want before the pick at %d", idx, pick)
		}
	})

	t.Run("renders the Kaneo epic close step before parallel-wave step 1.1", func(t *testing.T) {
		closeStep := KaneoEpicCloseStep(scribeCall)
		pickEpic := strings.SplitN(afterMarker(t, waveSection(t, text), "### 1. Pick the epic"), "### 2.", 2)[0]
		idx := strings.Index(pickEpic, closeStep)
		if idx < 0 || idx >= strings.Index(pickEpic, "1. Load the") {
			t.Errorf("close step at %d is not before step 1.1", idx)
		}
		if idx >= strings.Index(pickEpic, kaneoPick) {
			t.Errorf("close step at %d is not before %q", idx, kaneoPick)
		}
	})

	t.Run("renders the Kaneo epic close step before plain parallel mode step 1.1", func(t *testing.T) {
		closeStep := KaneoEpicCloseStep(scribeCall)
		parallel := strings.SplitN(afterMarker(t, text, "\n## Parallel mode\n"), "### 2.", 2)[0]
		idx := strings.Index(parallel, closeStep)
		if idx < 0 || idx >= strings.Index(parallel, "1. Load the") {
			t.Errorf("close step at %d is not before step 1.1", idx)
		}
	})
}
