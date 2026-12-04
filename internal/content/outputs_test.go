package content

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	root "github.com/elvisgastelum/agent-config/content"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func TestCheckOutputsLadder(t *testing.T) {
	if err := CheckOutputs("ladder", LadderOutputs()); err != nil {
		t.Fatal(err)
	}
}

func TestEveryOutputRenders(t *testing.T) {
	for _, o := range LadderOutputs() {
		t.Run(o.Template, func(t *testing.T) {
			var got string
			switch {
			case o.Kind == KindSkill:
				got = SkillMarkdown(tiers.Claude, testModels, 350)
			case o.Kind == KindBlock:
				got = InstructionsBlock(tiers.Claude, 350)
			case o.Name == tiers.Orchestrator:
				got = OrchestratorBody(tiers.Claude, testModels)
			default:
				found := false
				for _, r := range tiers.Roles {
					if o.Template == "ladder/agent-"+string(r)+templateSuffix {
						found = true
						for _, tier := range tiers.Tiers {
							if AgentBody(r, tier) == "" {
								t.Errorf("%s/%s rendered empty", r, tier)
							}
						}
						got = AgentBody(r, tiers.Fast)
					}
				}
				if !found {
					t.Fatalf("no role for template %s", o.Template)
				}
			}
			if strings.TrimSpace(got) == "" {
				t.Errorf("rendered empty")
			}
			if strings.Contains(got, "{{") || strings.Contains(got, "<no value>") {
				t.Errorf("unrendered template text in output")
			}
		})
	}
}

func TestCheckOutputsErrors(t *testing.T) {
	tests := []struct {
		name string
		outs []Output
		want string
	}{
		{"template used by two outputs", append(append([]Output{}, LadderOutputs()...), Output{KindAgent, "dup", "ladder/block.md.tmpl"}), "used by 2 outputs"},
		{"unused template", LadderOutputs()[1:], "used by no output"},
		{"missing template", append(append([]Output{}, LadderOutputs()...), Output{KindAgent, "ghost", "ladder/nope.md.tmpl"}), "names a missing template"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckOutputs("ladder", tt.outs)
			if err == nil {
				t.Fatal("want error, got nil")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q lacks %q", err, tt.want)
			}
		})
	}
}

func TestRenderMissingKeyErrors(t *testing.T) {
	if _, err := Render("ladder/block.md.tmpl", map[string]any{}); err == nil {
		t.Error("want an error for a missing map key")
	}
	if _, err := Render("ladder/nope.md.tmpl", nil); err == nil {
		t.Error("want an error for a missing template file")
	}
}

func TestSharedFragmentsAreUsed(t *testing.T) {
	defineRe := regexp.MustCompile(`\{\{-?\s*define "([^"]+)"`)
	var ladder strings.Builder
	entries, err := fs.ReadDir(root.FS, "ladder")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		b, err := fs.ReadFile(root.FS, "ladder/"+e.Name())
		if err != nil {
			t.Fatal(err)
		}
		ladder.Write(b)
	}
	frags := SharedFragments()
	if len(frags) == 0 {
		t.Fatal("no shared fragments")
	}
	for _, f := range frags {
		b, err := fs.ReadFile(root.FS, f)
		if err != nil {
			t.Fatal(err)
		}
		m := defineRe.FindStringSubmatch(string(b))
		if m == nil {
			t.Errorf("%s defines no template", f)
			continue
		}
		if !strings.Contains(ladder.String(), `{{template "`+m[1]+`"`) {
			t.Errorf("%s: fragment %q is referenced by no ladder template", f, m[1])
		}
	}
}

func TestEmbeddedFilesAreTemplates(t *testing.T) {
	err := fs.WalkDir(root.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || p == "embed.go" {
			return nil
		}
		if !strings.HasSuffix(p, templateSuffix) {
			t.Errorf("%s does not end in %s", p, templateSuffix)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestTeamSectionText(t *testing.T) {
	team := TeamSection()
	mustContain(t, "TeamSection", team, "## Team\n\nThese are the agents agent-config installs")
	if !strings.HasPrefix(team, "## Team\n\nThese are the agents agent-config installs") {
		t.Errorf("TeamSection does not start with the Team heading: %q", team[:min(len(team), 60)])
	}
	if body := AgentBody(tiers.RoleRead, tiers.Fast); !strings.HasSuffix(body, "\n\n"+team+"\n") {
		t.Errorf("AgentBody does not end with the team section")
	}
}

func TestReviewByRiskText(t *testing.T) {
	want := "none and low risk: `ladder-reviewer-balanced`; medium and high: `ladder-reviewer-deep`; `ladder-reviewer-fast` only when the user approved it"
	if got := ReviewByRisk(); got != want {
		t.Errorf("ReviewByRisk() = %q, want %q", got, want)
	}
}

func TestShadowsShared(t *testing.T) {
	if !shadowsShared("kaneo/team.md.tmpl") {
		t.Error(`"kaneo/team.md.tmpl" should shadow shared/team.md.tmpl`)
	}
	if shadowsShared("ladder/skill.md.tmpl") {
		t.Error(`"ladder/skill.md.tmpl" should not shadow a shared fragment`)
	}
}
