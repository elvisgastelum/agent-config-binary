package content

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/textedit"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const goldenBase = "../../testdata/golden/base"

type goldenConfig struct {
	Tiers    map[tiers.Runtime]tiers.TierMap `json:"tiers"`
	MinLines int                             `json:"minLines"`
}

type treeEntry struct{ path, sha string }

// coverage records what each runtime saw across every scenario.
type coverage struct {
	skill, block, orchestrator map[tiers.Runtime]bool
	agents                     map[tiers.Runtime]map[string]bool
}

func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl || i >= len(g) || i >= len(w) {
			return fmt.Sprintf("line %d differs:\n  golden: %q\n  go:     %q", i+1, wl, gl)
		}
	}
	return "no difference"
}

func runtimeOf(p string) (tiers.Runtime, bool) {
	switch {
	case strings.Contains(p, "/.claude/") || strings.HasSuffix(p, "CLAUDE.md"):
		return tiers.Claude, true
	case strings.Contains(p, "/opencode/") || strings.Contains(p, ".opencode/"):
		return tiers.OpenCode, true
	case strings.Contains(p, "/.codex/"):
		return tiers.Codex, true
	case strings.Contains(p, "/.pi/"):
		return tiers.Pi, true
	}
	return "", false
}

func readTree(t *testing.T, p string) []treeEntry {
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var out []treeEntry
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 3 || f[1] == "dir" {
			continue
		}
		out = append(out, treeEntry{f[0], f[2]})
	}
	return out
}

// agentText extracts the prompt body of an installed agent file.
func agentText(file, text string) (string, bool) {
	if strings.HasSuffix(file, ".toml") {
		const open = "developer_instructions = \"\"\"\n"
		i := strings.Index(text, open)
		if i < 0 || !strings.HasSuffix(text, "\"\"\"\n") {
			return "", false
		}
		return text[i+len(open) : len(text)-len("\"\"\"\n")], true
	}
	if !strings.HasPrefix(text, "---\n") {
		return "", false
	}
	const sep = "\n---\n\n"
	i := strings.Index(text[3:], sep)
	if i < 0 {
		return "", false
	}
	return text[3+i+len(sep):], true
}

func TestGoldenLadder(t *testing.T) {
	trees, err := filepath.Glob(filepath.Join(goldenBase, "*", "01-apply", "tree.txt"))
	if err != nil || len(trees) == 0 {
		t.Fatalf("no golden trees found: %v", err)
	}
	role := map[string]tiers.Role{}
	tier := map[string]tiers.Tier{}
	for _, r := range tiers.Roles {
		for _, ti := range tiers.Tiers {
			role[tiers.AgentName(r, ti)] = r
			tier[tiers.AgentName(r, ti)] = ti
		}
	}
	cov := coverage{
		skill: map[tiers.Runtime]bool{}, block: map[tiers.Runtime]bool{}, orchestrator: map[tiers.Runtime]bool{},
		agents: map[tiers.Runtime]map[string]bool{},
	}
	for _, rt := range tiers.Runtimes {
		cov.agents[rt] = map[string]bool{}
	}

	for _, treePath := range trees {
		applyDir := filepath.Dir(treePath)
		scenario := filepath.Base(filepath.Dir(applyDir))
		rawCfg, err := os.ReadFile(filepath.Join(applyDir, "config.json"))
		if err != nil {
			continue // not a ladder scenario: it installs no config
		}
		var cfg goldenConfig
		if err := json.Unmarshal(rawCfg, &cfg); err != nil {
			t.Fatalf("%s: config.json: %v", scenario, err)
		}
		if _, err := os.Stat(filepath.Join(goldenBase, scenario, "scenario.json")); err != nil {
			t.Fatalf("%s: %v", scenario, err)
		}
		for _, e := range readTree(t, treePath) {
			rt, ok := runtimeOf(e.path)
			if !ok || strings.Contains(e.path, "/backups/") {
				continue
			}
			base := filepath.Base(e.path)
			isSkill := strings.HasSuffix(e.path, "/skills/model-ladder/SKILL.md")
			isBlock := base == "CLAUDE.md" || base == "AGENTS.md"
			isAgent := strings.HasPrefix(base, "ladder-") && (strings.HasSuffix(base, ".md") || strings.HasSuffix(base, ".toml"))
			if !isSkill && !isBlock && !isAgent {
				continue
			}
			blob, err := os.ReadFile(filepath.Join(goldenBase, "_blobs", e.sha))
			if err != nil {
				t.Fatalf("%s: %v", e.path, err)
			}
			text := string(blob)
			models := LadderModels(rt, cfg.Tiers[rt])

			var got, want string
			switch {
			case isSkill:
				got, want = SkillMarkdown(rt, models, cfg.MinLines), text
				cov.skill[rt] = true
			case isBlock:
				begin := textedit.BlockBegin + "\n"
				i := strings.Index(text, begin+"## Model ladder")
				if i < 0 {
					continue // no ladder block in this file
				}
				rest := text[i+len(begin):]
				j := strings.Index(rest, "\n"+textedit.BlockEnd)
				if j < 0 {
					t.Errorf("%s/%s: unterminated block", scenario, e.path)
					continue
				}
				got, want = InstructionsBlock(rt, cfg.MinLines), rest[:j]
				cov.block[rt] = true
			default:
				body, ok := agentText(base, text)
				if !ok {
					t.Errorf("%s/%s: cannot extract the agent body", scenario, e.path)
					continue
				}
				stem := strings.TrimSuffix(strings.TrimSuffix(base, ".md"), ".toml")
				want = body
				if stem == tiers.Orchestrator {
					got = OrchestratorBody(rt, models)
					cov.orchestrator[rt] = true
				} else if r, ok := role[stem]; ok {
					got = AgentBody(r, tier[stem])
					cov.agents[rt][stem] = true
				} else {
					t.Errorf("%s/%s: unknown ladder agent %s", scenario, e.path, stem)
					continue
				}
			}
			t.Run(scenario+"/"+strings.TrimPrefix(e.path, "HOME/"), func(t *testing.T) {
				if got != want {
					t.Error(firstDiff(got, want))
				}
			})
		}
	}

	for _, rt := range tiers.Runtimes {
		if !cov.skill[rt] {
			t.Errorf("%s: no skill golden checked", rt)
		}
		if !cov.block[rt] {
			t.Errorf("%s: no instructions block golden checked", rt)
		}
		if !cov.orchestrator[rt] {
			t.Errorf("%s: no orchestrator golden checked", rt)
		}
		if n, want := len(cov.agents[rt]), len(tiers.Roles)*len(tiers.Tiers); n != want {
			t.Errorf("%s: %d of %d role-tier agents checked", rt, n, want)
		}
	}
}
