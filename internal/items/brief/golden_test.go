package brief

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

type goldenOp struct {
	Kind, Path, Label       string
	Content, Matcher, Event *string
	Command                 *string
	Executable              bool
}

type golden struct {
	Constants map[string]string `json:"constants"`
	Home      string            `json:"home"`
	Project   string            `json:"project"`
	Markdown  []struct {
		Runtime  tiers.Runtime
		Models   struct{ Fast, Balanced, Deep string }
		BriefDir string
		Text     string
	} `json:"markdown"`
	Ops []struct {
		Scope   string
		Runtime tiers.Runtime
		Ops     []goldenOp
	} `json:"ops"`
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
	raw, err := os.ReadFile("testdata/brief.json")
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
	if runtime.GOOS == "windows" {
		t.Skip(`hook matcher gains PowerShell on Windows (intended Windows difference from the TypeScript golden)`)
	}
	g := loadGolden(t)
	want := map[string]string{
		"BRIEF_HINT":           Hint,
		"FAST_REVIEW_APPROVAL": FastReviewApproval,
		"BRIEF_GUARD_MATCHER":  GuardMatcher,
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
	eq(t, "GuardMatcher", GuardMatcher, "^(?:Agent|Task|Bash|Write|mcp__t3-code__delegate_task|mcp__t3-code__t3_thread_launch|mcp__t3-code__create_threads)$")
}

func TestGoldenMarkdown(t *testing.T) {
	g := loadGolden(t)
	if len(g.Markdown) != 16 {
		t.Fatalf("fixture has %d markdown entries, want 16", len(g.Markdown))
	}
	perRuntime := map[tiers.Runtime]int{}
	for _, c := range g.Markdown {
		perRuntime[c.Runtime]++
		ms := content.Models{Fast: c.Models.Fast, Balanced: c.Models.Balanced, Deep: c.Models.Deep}
		eq(t, fmt.Sprintf("Markdown(%s, %s, %s)", c.Runtime, c.Models.Fast, c.BriefDir), tsText(t, Markdown(c.Runtime, ms, c.BriefDir)), c.Text)
	}
	for _, r := range tiers.Runtimes {
		if perRuntime[r] != 4 {
			t.Errorf("fixture has %d entries for runtime %s, want 4", perRuntime[r], r)
		}
	}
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

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func TestGoldenOps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip(`hook matcher gains PowerShell and skill text gains the Git for Windows paragraph (intended Windows differences from the TypeScript golden)`)
	}
	g := loadGolden(t)
	if len(g.Ops) != 8 {
		t.Fatalf("fixture has %d op groups, want 8", len(g.Ops))
	}
	p := paths.New(map[string]string{"HOME": g.Home}, paths.Posix(), func() string { return g.Home })
	ctx := catalog.Context{Config: config.Default(), Paths: p}
	for _, c := range g.Ops {
		name := c.Scope + "/" + string(c.Runtime)
		project, base := "", g.Home
		if c.Scope == "project" {
			project, base = g.Project, g.Project
		}
		got := Ops(ctx, config.Entry{Item: content.Brief, Project: project, Runtimes: []tiers.Runtime{c.Runtime}}, c.Runtime)
		var want []goldenOp
		for _, w := range c.Ops {
			// The TypeScript guard is a script; here it is `agi hook brief-guard`.
			if strings.HasSuffix(w.Path, "hooks/agent-config/brief-guard.mjs") {
				continue
			}
			want = append(want, w)
		}
		if len(got) != len(want) {
			t.Errorf("%s: got %d ops, want %d", name, len(got), len(want))
			continue
		}
		for i, w := range want {
			op := got[i]
			label := fmt.Sprintf("%s op %d (%s)", name, i, w.Path)
			eq(t, label+" path", op.Path, filepath.Join(base, w.Path))
			eq(t, label+" kind", string(op.Kind), w.Kind)
			eq(t, label+" label", op.Label, w.Label)
			eq(t, label+" runtime", string(op.Runtime), string(c.Runtime))
			eq(t, label+" component", op.Component, "catalog")
			eq(t, label+" item", op.Item, "")
			if w.Kind == "file" {
				eq(t, label+" content", op.Content, str(w.Content))
				if op.Executable != w.Executable {
					t.Errorf("%s: executable = %v, want %v", label, op.Executable, w.Executable)
				}
				continue
			}
			eq(t, label+" matcher", op.Matcher, str(w.Matcher))
			eq(t, label+" event", op.Event, str(w.Event))
			if op.Kind != manifest.KindJSONHook {
				t.Errorf("%s: kind = %s", label, op.Kind)
			}
			wantCmd := hookcmd.ShimPath(p)
			if project != "" {
				wantCmd = "agi"
			}
			eq(t, label+" command", op.Command, wantCmd)
			if strings.Join(op.Args, " ") != "hook brief-guard" || len(op.Args) != 2 {
				t.Errorf("%s: args = %q", label, op.Args)
			}
			eq(t, label+" onFailure", op.OnFailure, "block")
		}
	}
}
