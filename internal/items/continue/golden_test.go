package continueitem

import (
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type models struct{ Fast, Balanced, Deep string }

type golden struct {
	Constants     map[string]string `json:"constants"`
	EpicPRQuery   string            `json:"epicPrQuery"`
	ActionCommand []struct {
		Runtime tiers.Runtime
		Name    string
		Text    string
	} `json:"actionCommand"`
	ContinueCommand []struct {
		Runtime tiers.Runtime
		Text    string
	} `json:"continueCommand"`
	KaneoEpicCloseStep []struct {
		Scribe, Text string
	} `json:"kaneoEpicCloseStep"`
	ActionFrontmatter []struct {
		Runtime                     tiers.Runtime
		Name, Summary, ArgumentHint string
		Text                        string
	} `json:"actionFrontmatter"`
	ContinueMarkdown []struct {
		Runtime  tiers.Runtime
		Models   models
		BriefDir string
		Text     string
	} `json:"continueMarkdown"`
}

// firstDiff reports the first differing byte offset with context from both texts.
func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	ctx := func(s string) string {
		lo, hi := max(i-30, 0), min(i+30, len(s))
		if lo > len(s) {
			lo = len(s)
		}
		return s[lo:hi]
	}
	return fmt.Sprintf("first difference at byte %d (got %d bytes, want %d):\n  golden: %q\n  go:     %q", i, len(got), len(want), ctx(want), ctx(got))
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	raw, err := os.ReadFile("testdata/continue.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func eq(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %s", name, firstDiff(got, want))
	}
}

func TestGoldenConstants(t *testing.T) {
	g := loadGolden(t)
	want := map[string]string{
		"CONTINUE":      content.Continue,
		"PARALLEL_WAVE": content.ParallelWave,
		"ARGUMENT_HINT": ArgumentHint,
		"GH_STATE":      GHState,
		"CODEX_POLICY":  CodexPolicy,
	}
	if len(g.Constants) != len(want) {
		t.Errorf("fixture has %d constants, test maps %d", len(g.Constants), len(want))
	}
	for key, w := range g.Constants {
		got, ok := want[key]
		if !ok {
			t.Errorf("constant %s has no Go counterpart", key)
			continue
		}
		eq(t, key, got, w)
	}
	eq(t, "epicPrQuery", EpicPRQuery(), g.EpicPRQuery)
}

// tsText turns the Windows-only Git for Windows paragraph back into the TypeScript text, so
// the rest of the produced text is still compared with the golden on Windows.
func tsText(t *testing.T, s string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		if strings.Contains(s, content.PythonFallback) && !strings.Contains(s, content.PythonFallbackWindows) {
			t.Errorf("text has the store fallback paragraph without the Windows one (content.PythonFallbackWindows)")
		}
		return strings.ReplaceAll(s, content.PythonFallbackWindows, content.PythonFallback)
	}
	return s
}

func TestGoldenTexts(t *testing.T) {
	g := loadGolden(t)
	if len(g.ActionCommand) != 4 || len(g.ContinueCommand) != 4 {
		t.Fatalf("command fixtures have %d and %d entries, want 4 each", len(g.ActionCommand), len(g.ContinueCommand))
	}
	for _, c := range g.ActionCommand {
		eq(t, "actionCommand "+string(c.Runtime), ActionCommand(c.Runtime, c.Name), c.Text)
	}
	for _, c := range g.ContinueCommand {
		eq(t, "continueCommand "+string(c.Runtime), ContinueCommand(c.Runtime), c.Text)
	}
	if len(g.KaneoEpicCloseStep) != 4 {
		t.Fatalf("kaneoEpicCloseStep has %d entries, want 4", len(g.KaneoEpicCloseStep))
	}
	for _, c := range g.KaneoEpicCloseStep {
		eq(t, "kaneoEpicCloseStep "+c.Scribe, KaneoEpicCloseStep(c.Scribe), c.Text)
	}
	if len(g.ActionFrontmatter) != 8 {
		t.Fatalf("actionFrontmatter has %d entries, want 8", len(g.ActionFrontmatter))
	}
	for _, c := range g.ActionFrontmatter {
		eq(t, fmt.Sprintf("actionFrontmatter(%s, %s)", c.Runtime, c.Name),
			ActionFrontmatter(c.Runtime, c.Name, c.Summary, c.ArgumentHint), c.Text)
	}
	if len(g.ContinueMarkdown) != 8 {
		t.Fatalf("continueMarkdown has %d entries, want 8", len(g.ContinueMarkdown))
	}
	for _, c := range g.ContinueMarkdown {
		ms := content.Models{Fast: c.Models.Fast, Balanced: c.Models.Balanced, Deep: c.Models.Deep}
		eq(t, fmt.Sprintf("continueMarkdown(%s, %s)", c.Runtime, c.Models.Fast),
			tsText(t, Markdown(c.Runtime, ms, c.BriefDir)), c.Text)
	}
}

func TestOutputs(t *testing.T) {
	outs := Outputs()
	if err := content.CheckOutputs("continue", outs); err != nil {
		t.Fatal(err)
	}
	if len(outs) != 3 {
		t.Errorf("got %d outputs, want 3", len(outs))
	}
}
