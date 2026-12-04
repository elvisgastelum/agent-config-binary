package planning_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/loop"
	pl "github.com/elvisgastelum/agent-config/internal/items/planning"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Ported from tests/planning.test.ts: planningMarkdown, planner agents, the read-only rule and
// stop line, the instructions block and the guard install. The tests that run the .mjs guard
// belong to the Go guard (RIG-42), and the model-ladder and brief ones to their own items.

var models = content.Models{Fast: "fast-model", Balanced: "balanced-model", Deep: "deep-model"}

func modelOf(tier tiers.Tier) string {
	return map[tiers.Tier]string{tiers.Fast: models.Fast, tiers.Balanced: models.Balanced, tiers.Deep: models.Deep}[tier]
}

func mustContain(t *testing.T, name, text, want string) {
	t.Helper()
	if !strings.Contains(text, want) {
		t.Errorf("%s lacks %q", name, want)
	}
}

func mustNotContain(t *testing.T, name, text, bad string) {
	t.Helper()
	if strings.Contains(text, bad) {
		t.Errorf("%s contains %q", name, bad)
	}
}

func TestPlanningMarkdownNamesPlanners(t *testing.T) {
	text := pl.PlanningMarkdown(tiers.Claude, models)
	mustContain(t, "skill", text, loop.PhasePrefix+" plan")
	mustContain(t, "skill", text, loop.PhasePrefix+" "+pl.DraftPhase)
	mustContain(t, "skill", text, loop.PhasePrefix+" review")
	for _, tier := range tiers.Tiers {
		mustContain(t, "skill", text, "`"+pl.PlannerName(tier)+"` ("+modelOf(tier)+")")
	}
	mustContain(t, "skill", text, "Classification, gap reviews and every review run on `planner-deep`")
	for _, k := range pl.PlanKinds {
		mustContain(t, "skill", text, fmt.Sprintf("%s %d", k.Name, k.FanOut))
	}
	mustContain(t, "skill", text, pl.PlanStorePath)
	mustContain(t, "skill", text, "`"+content.StoreWritePrefix+"`")
}

func TestStorePathRuleInSkillAndPlanners(t *testing.T) {
	want := "Write the store path out in full in every shell command, never through a shell variable: the planning guard cannot follow a variable and denies the command."
	if pl.StorePathRule != want {
		t.Errorf("StorePathRule = %q", pl.StorePathRule)
	}
	for _, rt := range tiers.Runtimes {
		mustContain(t, "skill for "+string(rt), pl.PlanningMarkdown(rt, models), pl.StorePathRule)
	}
	for _, tier := range tiers.Tiers {
		mustContain(t, "planner "+string(tier), pl.PlannerBody(tier), pl.StorePathRule)
	}
}

func TestBusyTimeoutExplained(t *testing.T) {
	text := pl.PlanningMarkdown(tiers.Claude, models)
	mustContain(t, "skill", text, "`busy_timeout` makes a write wait up to 5 seconds while another session is writing the store")
	mustContain(t, "skill", text, loop.StoreMigration.AddPRURL)
	mustContain(t, "skill", text, content.PythonFallback)
	mustContain(t, "PythonFallback", content.PythonFallback, "never two statements on one line")
	mustNotContain(t, "skill", text, ".timeout")
}

func TestDraftsStartOnTheirPlannerAndClimb(t *testing.T) {
	section, _, _ := strings.Cut(strings.SplitN(pl.PlanningMarkdown(tiers.Claude, models), "## 5. ", 2)[1], "\n## ")
	for _, k := range pl.PlanKinds {
		mustContain(t, "section 5", section, k.Name+" `"+pl.PlannerName(k.Start)+"`")
	}
	mustContain(t, "section 5", section, "on `"+pl.ReviewVerdictRevise+"` or `"+pl.DraftStatusEscalate+"`")
	mustContain(t, "section 5", section, "every finding earlier reviews of a draft raised")
	mustContain(t, "section 5", section, "When the deep planner's draft still fails its review, stop climbing")
}

func TestQuestionToolPerRuntime(t *testing.T) {
	mustContain(t, "claude skill", pl.PlanningMarkdown(tiers.Claude, models), "AskUserQuestion")
	mustNotContain(t, "opencode skill", pl.PlanningMarkdown(tiers.OpenCode, models), "AskUserQuestion")
}

func TestNextCommandsInEachRuntimesForm(t *testing.T) {
	mustContain(t, "codex skill", pl.PlanningMarkdown(tiers.Codex, models), "`$continue parallel-wave`")
	mustContain(t, "pi skill", pl.PlanningMarkdown(tiers.Pi, models), "`/brief <EPIC-ID>`")
}

func TestPlannerAgentsShareDraftRules(t *testing.T) {
	var bodies []string
	for _, tier := range tiers.Tiers {
		body := pl.PlannerBody(tier)
		bodies = append(bodies, body)
		mustContain(t, "planner "+string(tier), body, content.WaveRule)
		mustContain(t, "planner "+string(tier), body, "`"+content.StoreWritePrefix+"`")
		mustContain(t, "planner "+string(tier), body, "`"+loop.PhasePrefix+" "+pl.DraftPhase+"`")
		mustContain(t, "planner "+string(tier), body, pl.ReviewVerdictRevise)
		mustContain(t, "planner "+string(tier), body, "first delete any earlier draft (its ticket_sessions, blocks, tickets and epics)")
	}
	mustContain(t, "planner fast", bodies[0], "reply `"+pl.DraftStatusEscalate+"` early")
	mustContain(t, "planner deep", bodies[2], "the last rung")
	if bodies[0] == bodies[1] || bodies[1] == bodies[2] || bodies[0] == bodies[2] {
		t.Error("planner bodies are not three distinct texts")
	}
}

func TestPlannerDescriptions(t *testing.T) {
	mustContain(t, "fast description", pl.PlannerDescription(tiers.Fast, "haiku"), "(haiku)")
	mustContain(t, "fast description", pl.PlannerDescription(tiers.Fast, ""), "(session model)")
	mustContain(t, "deep description", pl.PlannerDescription(tiers.Deep, "opus"), "reviews every plan")
}

func reportOf(rt tiers.Runtime) string {
	report := strings.SplitN(pl.PlanningMarkdown(rt, models), "## 8. Report", 2)[1]
	report, _, _ = strings.Cut(report, "\n## ")
	return report
}

func TestReadOnlyRule(t *testing.T) {
	const want = "This run is read-only: it changes no file outside .plans/ and no tracker item except this plan's own epics and stories."
	if pl.ReadOnlySentence != want {
		t.Errorf("ReadOnlySentence = %q", pl.ReadOnlySentence)
	}
	for _, rt := range tiers.Runtimes {
		mustContain(t, "skill for "+string(rt), pl.PlanningMarkdown(rt, models), want)
	}
}

func TestStopLines(t *testing.T) {
	variants := []struct {
		name, cond string
		line       func(pl.Stops) string
		want       func(b, c string) string
	}{
		{"both", "`brief` and `continue`", func(s pl.Stops) string { return s.Both },
			func(b, c string) string {
				return "Planning done. Start the work in a fresh session: " + b + " <EPIC-ID> or " + c + "."
			}},
		{"brief", "only `brief`", func(s pl.Stops) string { return s.Brief },
			func(b, _ string) string {
				return "Planning done. Start the work in a fresh session: " + b + " <EPIC-ID>."
			}},
		{"continue", "only `continue`", func(s pl.Stops) string { return s.Continue },
			func(_, c string) string { return "Planning done. Start the work in a fresh session: " + c + "." }},
		{"none", "none", func(s pl.Stops) string { return s.None },
			func(_, _ string) string {
				return "Planning done. Work the tickets by hand from the store in a fresh session."
			}},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			for _, rt := range tiers.Runtimes {
				b, c, otherB, otherC := "/brief", "/continue", "$brief", "$continue"
				if rt == tiers.Codex {
					b, c, otherB, otherC = "$brief", "$continue", "/brief", "/continue"
				}
				want := v.want(b, c)
				if got := v.line(pl.StopLines(rt)); got != want {
					t.Errorf("stopLines(%s).%s = %q, want %q", rt, v.name, got, want)
				}
				prefix := "With " + v.cond
				if v.name == "none" {
					prefix = "With none"
				}
				mustContain(t, "report for "+string(rt), reportOf(rt), "- "+prefix+" installed: `"+want+"`")
				mustNotContain(t, "report for "+string(rt), reportOf(rt), otherB)
				mustNotContain(t, "report for "+string(rt), reportOf(rt), otherC)
			}
		})
	}
}

func TestReportEndsWithStopLineRule(t *testing.T) {
	for _, rt := range tiers.Runtimes {
		blocks := strings.Split(strings.TrimSpace(reportOf(rt)), "\n\n")
		last := blocks[len(blocks)-1]
		if !strings.HasPrefix(last, "End the report with exactly the matching stop line") {
			t.Errorf("%s: last report block starts %q", rt, last[:min(len(last), 50)])
		}
		lines := strings.Split(last, "\n")
		if got, want := lines[len(lines)-1], "- With none installed: `"+pl.StopLines(rt).None+"`"; got != want {
			t.Errorf("%s: last report line = %q, want %q", rt, got, want)
		}
	}
}

func TestNotAuthorizationSentence(t *testing.T) {
	const want = "A planning report is not authorization to implement; its next command belongs to a fresh session."
	if pl.NotAuthorizationSentence != want {
		t.Errorf("NotAuthorizationSentence = %q", pl.NotAuthorizationSentence)
	}
	mustNotContain(t, "NotAuthorizationSentence", pl.NotAuthorizationSentence, "/")
	mustNotContain(t, "NotAuthorizationSentence", pl.NotAuthorizationSentence, "$")
}

func TestTrackerException(t *testing.T) {
	mustContain(t, "ReadOnlySentence", pl.ReadOnlySentence, "no tracker item except this plan's own epics and stories")
	mustNotContain(t, "ReadOnlySentence", pl.ReadOnlySentence, "gap")
	if !strings.HasSuffix(pl.ReadOnlySentence, "except this plan's own epics and stories.") {
		t.Error("ReadOnlySentence does not end with the tracker exception")
	}
}

func TestBlockSentences(t *testing.T) {
	mustContain(t, "block", pl.PlanningInstructionsBlock, pl.NotAuthorizationSentence)
	mustContain(t, "block", pl.PlanningInstructionsBlock, pl.ReadOnlySentence)
	for _, rt := range tiers.Runtimes {
		mustContain(t, "skill for "+string(rt), pl.PlanningMarkdown(rt, models), pl.ReadOnlySentence)
	}
}

const (
	blockBegin = "<!-- BEGIN agent-config:planning:"
	blockEnd   = "<!-- END agent-config:planning -->"
)

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func userInstructions(s *sandbox) map[tiers.Runtime]string {
	p := s.app.Paths()
	return map[tiers.Runtime]string{
		tiers.Claude:   filepath.Join(p.ClaudeDir(), "CLAUDE.md"),
		tiers.OpenCode: filepath.Join(p.OpencodeDir(), "AGENTS.md"),
		tiers.Codex:    filepath.Join(p.CodexDir(), "AGENTS.md"),
		tiers.Pi:       filepath.Join(p.PiDir(), "AGENTS.md"),
	}
}

func entryFor(project string, rts ...tiers.Runtime) config.Entry {
	return config.Entry{Item: pl.Planning, Project: project, Runtimes: rts}
}

func TestBlockInstalledInEachRuntimesInstructions(t *testing.T) {
	s := newSandbox(t)
	p := s.app.Paths()
	configs := []string{filepath.Join(p.CodexDir(), "config.toml"), filepath.Join(p.PiDir(), "config.json"), filepath.Join(p.PiDir(), "settings.json")}
	s.install(t, s.config(entryFor("", tiers.Runtimes...)))
	for rt, path := range userInstructions(s) {
		text := readFile(t, path)
		start := strings.Index(text, blockBegin)
		if start < 0 {
			t.Errorf("%s: %s has no planning block", rt, path)
			continue
		}
		mustContain(t, path, text, pl.PlanningInstructionsBlock)
		if end := strings.Index(text, blockEnd); end <= start {
			t.Errorf("%s: block end at %d, begin at %d", path, end, start)
		}
	}
	for _, c := range configs {
		if exists(c) {
			t.Errorf("%s was written", c)
		}
	}
}

func TestProjectAgentsMDGetsOneBlock(t *testing.T) {
	s := newSandbox(t)
	s.install(t, s.config(entryFor(s.project, tiers.Runtimes...)))
	agents := readFile(t, filepath.Join(s.project, "AGENTS.md"))
	for name, n := range map[string]int{blockBegin: strings.Count(agents, blockBegin), blockEnd: strings.Count(agents, blockEnd), pl.PlanningInstructionsBlock: strings.Count(agents, pl.PlanningInstructionsBlock)} {
		if n != 1 {
			t.Errorf("AGENTS.md has %d of %q, want 1", n, name)
		}
	}
	claude := readFile(t, filepath.Join(s.project, "CLAUDE.md"))
	if n := strings.Count(claude, blockBegin); n != 1 {
		t.Errorf("CLAUDE.md has %d begin markers, want 1", n)
	}
	if n := strings.Count(claude, blockEnd); n != 1 {
		t.Errorf("CLAUDE.md has %d end markers, want 1", n)
	}
}

func TestUninstallRemovesBlock(t *testing.T) {
	s := newSandbox(t)
	s.install(t, s.config(entryFor("", tiers.Runtimes...)))
	s.uninstall(t, catalog.EntryKey(pl.Planning, ""))
	for rt, path := range userInstructions(s) {
		if !exists(path) {
			continue
		}
		text := readFile(t, path)
		mustNotContain(t, string(rt)+" instructions", text, blockBegin)
		mustNotContain(t, string(rt)+" instructions", text, blockEnd)
	}
}

func settingsEntries(t *testing.T, s *sandbox) []any {
	t.Helper()
	path := filepath.Join(s.app.Paths().ClaudeDir(), "settings.json")
	if !exists(path) {
		return nil
	}
	var doc struct {
		Hooks map[string][]any
	}
	if err := json.Unmarshal([]byte(readFile(t, path)), &doc); err != nil {
		t.Fatal(err)
	}
	var out []any
	for _, e := range doc.Hooks["PreToolUse"] {
		if strings.Contains(fmt.Sprint(e), pl.PlanningGuardName) {
			out = append(out, e)
		}
	}
	return out
}

func TestGuardEntryHasPlanningGuardMatcher(t *testing.T) {
	s := newSandbox(t)
	s.install(t, s.config(entryFor("", tiers.Claude)))
	entries := settingsEntries(t, s)
	if len(entries) != 1 {
		t.Fatalf("got %d planning guard entries, want 1", len(entries))
	}
	if m := entries[0].(map[string]any)["matcher"]; m != pl.PlanningGuardMatcher {
		t.Errorf("matcher = %v, want %s", m, pl.PlanningGuardMatcher)
	}
}

func TestOtherRuntimesGetNoGuard(t *testing.T) {
	for _, rt := range []tiers.Runtime{tiers.OpenCode, tiers.Codex, tiers.Pi} {
		s := newSandbox(t)
		cfg := s.config(entryFor("", rt))
		plan := s.plan(t, cfg)
		if len(plan.Ops) == 0 {
			t.Errorf("%s: empty plan", rt)
		}
		for _, p := range plan.Ops {
			if p.Op.Kind == manifest.KindJSONHook || strings.Contains(fmt.Sprint(p.Op), pl.PlanningGuardName) {
				t.Errorf("%s: plan holds a guard op %v", rt, p.Op)
			}
		}
		s.install(t, cfg)
		if exists(filepath.Join(s.app.Paths().ClaudeDir(), "settings.json")) {
			t.Errorf("%s: install wrote Claude settings", rt)
		}
	}
}

func TestApplyingTwiceKeepsOneGuardEntry(t *testing.T) {
	s := newSandbox(t)
	cfg := s.config(entryFor("", tiers.Claude))
	s.install(t, cfg)
	s.install(t, cfg)
	if n := len(settingsEntries(t, s)); n != 1 {
		t.Errorf("got %d planning guard entries, want 1", n)
	}
}

func TestUninstallRemovesGuardEntry(t *testing.T) {
	s := newSandbox(t)
	s.install(t, s.config(entryFor("", tiers.Claude)))
	if n := len(settingsEntries(t, s)); n != 1 {
		t.Fatalf("got %d planning guard entries before uninstall, want 1", n)
	}
	s.uninstall(t, catalog.EntryKey(pl.Planning, ""))
	if n := len(settingsEntries(t, s)); n != 0 {
		t.Errorf("got %d planning guard entries after uninstall, want 0", n)
	}
}
