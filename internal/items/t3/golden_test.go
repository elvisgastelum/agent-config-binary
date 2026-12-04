package t3

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type goldenModels struct{ Fast, Balanced, Deep string }

type golden struct {
	Constants   map[string]string `json:"constants"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Composed    []string          `json:"composed"`
	Home        string            `json:"home"`
	Project     string            `json:"project"`
	Blocks      []struct {
		Runtimes []tiers.Runtime
		Text     string
	} `json:"blocks"`
	Kaneo      string `json:"kaneo"`
	PerRuntime []struct {
		Runtime      tiers.Runtime
		Question     string
		QuestionTool *string
		Brief        string
		Planning     string
		WithModels   []struct {
			Models   goldenModels
			Skill    string
			Continue string
		}
	} `json:"perRuntime"`
	Ops []struct {
		Scope    string
		Runtimes []tiers.Runtime
		Runtime  tiers.Runtime
		Ops      []struct {
			Kind, Path, Label, Content string
			Markers                    [][2]string
		}
	} `json:"ops"`
}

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

func eq(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: %s", name, firstDiff(got, want))
	}
}

func loadGolden(t *testing.T) golden {
	t.Helper()
	raw, err := os.ReadFile("testdata/t3.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	return g
}

func TestGoldenConstants(t *testing.T) {
	g := loadGolden(t)
	want := map[string]string{
		"T3_ITEM":            ID,
		"T3_SKILL":           Skill,
		"T3_SERVER":          content.T3Server,
		"T3_GATE":            content.T3Gate,
		"T3_SECTION_HEADING": content.T3SectionHeading,
		"VISUAL_RULE":        VisualRule,
		"T3_DELEGATE_TOOL":   content.T3DelegateTool,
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
	eq(t, "Title", Item.Title, g.Title)
	eq(t, "Description", Item.Description, g.Description)
	if !reflect.DeepEqual(Composer.Targets, g.Composed) {
		t.Errorf("composer targets = %v, want %v", Composer.Targets, g.Composed)
	}
	eq(t, "Composer.Item", Composer.Item, ID)
}

func TestGoldenBlocks(t *testing.T) {
	g := loadGolden(t)
	if len(g.Blocks) != 6 {
		t.Fatalf("fixture has %d blocks, want 6", len(g.Blocks))
	}
	for _, b := range g.Blocks {
		eq(t, fmt.Sprintf("InstructionsBlock(%v)", b.Runtimes), InstructionsBlock(b.Runtimes), b.Text)
	}
}

func TestGoldenSections(t *testing.T) {
	g := loadGolden(t)
	eq(t, "KaneoSection", KaneoSection(), g.Kaneo)
	if len(g.PerRuntime) != len(tiers.Runtimes) {
		t.Fatalf("fixture has %d runtimes, want %d", len(g.PerRuntime), len(tiers.Runtimes))
	}
	for _, c := range g.PerRuntime {
		rt := c.Runtime
		tool := ""
		if c.QuestionTool != nil {
			tool = *c.QuestionTool
		}
		eq(t, "QuestionTools["+string(rt)+"]", QuestionTools[rt], tool)
		eq(t, "QuestionRule("+string(rt)+")", QuestionRule(rt), c.Question)
		eq(t, "BriefSection("+string(rt)+")", BriefSection(rt), c.Brief)
		eq(t, "PlanningSection("+string(rt)+")", PlanningSection(rt), c.Planning)
		if len(c.WithModels) != 2 {
			t.Fatalf("%s: fixture has %d model sets, want 2", rt, len(c.WithModels))
		}
		for _, m := range c.WithModels {
			ms := Models(m.Models)
			name := fmt.Sprintf("(%s, %q)", rt, m.Models.Fast)
			eq(t, "SkillMarkdown"+name, SkillMarkdown(rt, ms), m.Skill)
			eq(t, "ContinueSection"+name, ContinueSection(rt, ms), m.Continue)
		}
	}
	// The second model set is the default config's tiers.
	cfg := config.Default()
	for _, c := range g.PerRuntime {
		tm := cfg.Tiers[c.Runtime]
		if got := c.WithModels[1].Models; got.Fast != tm[tiers.Fast].Model || got.Deep != tm[tiers.Deep].Model {
			t.Errorf("%s: fixture default models %v differ from the Go defaults", c.Runtime, got)
		}
	}
}

func TestGoldenOps(t *testing.T) {
	g := loadGolden(t)
	if len(g.Ops) != 12 {
		t.Fatalf("fixture has %d op groups, want 12", len(g.Ops))
	}
	p := paths.New(map[string]string{"HOME": g.Home}, paths.Posix(), func() string { return g.Home })
	ctx := catalog.Context{Config: config.Default(), Paths: p}
	for _, c := range g.Ops {
		name := fmt.Sprintf("%s/%s/%v", c.Scope, c.Runtime, c.Runtimes)
		project, base := "", g.Home
		if c.Scope == "project" {
			project, base = g.Project, g.Project
		}
		got := Item.Ops(ctx, config.Entry{Item: ID, Project: project, Runtimes: slices.Clone(c.Runtimes)}, c.Runtime)
		if len(got) != len(c.Ops) {
			t.Errorf("%s: got %d ops, want %d", name, len(got), len(c.Ops))
			continue
		}
		for i, w := range c.Ops {
			op := got[i]
			label := fmt.Sprintf("%s op %d (%s)", name, i, w.Path)
			eq(t, label+" path", op.Path, filepath.Join(base, w.Path))
			eq(t, label+" kind", string(op.Kind), w.Kind)
			eq(t, label+" label", op.Label, w.Label)
			eq(t, label+" content", op.Content, w.Content)
			eq(t, label+" runtime", string(op.Runtime), string(c.Runtime))
			eq(t, label+" component", op.Component, "catalog")
			if len(op.Markers) != len(w.Markers) || (len(w.Markers) > 0 && !reflect.DeepEqual([][2]string(op.Markers), w.Markers)) {
				t.Errorf("%s: markers = %v, want %v", label, op.Markers, w.Markers)
			}
		}
	}
}

func TestComposerSections(t *testing.T) {
	ctx := catalog.Context{Config: config.Default()}
	for _, target := range Composer.Targets {
		s, ok := Composer.Section(ctx, config.Entry{}, target, tiers.Claude)
		if !ok || s == "" {
			t.Errorf("target %s: no section", target)
		}
	}
	if _, ok := Composer.Section(ctx, config.Entry{}, "other", tiers.Claude); ok {
		t.Error("an unknown target got a section")
	}
}
