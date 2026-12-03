package main

import "strings"

// Scenario is one recorded install/uninstall case.
type Scenario struct {
	Name     string
	Item     string
	Project  bool
	Runtimes []string
	Settings []string
	// Seed maps "HOME/rel" or "PROJECT/rel" to file content written before the run.
	Seed map[string]string
}

var allRuntimes = []string{"claude", "opencode", "codex", "pi"}

var items = []string{
	"model-ladder", "kaneo", "commit", "continue", "brief", "planning",
	"t3-code-integration", "figma-source-of-truth", "statusline",
	"bypass-permissions", "fix-claude-code-permissions",
}

// Items returns the catalog items in catalog order.
func Items() []string { return append([]string(nil), items...) }

func scopeName(project bool) string {
	if project {
		return "project"
	}
	return "user"
}

func flags(s string) []string { return strings.Fields(s) }

// Scenarios returns the full matrix in deterministic order.
func Scenarios() []Scenario {
	var out []Scenario
	add := func(name, item string, project bool, runtimes []string, settings string) *Scenario {
		out = append(out, Scenario{Name: name, Item: item, Project: project, Runtimes: runtimes, Settings: flags(settings)})
		return &out[len(out)-1]
	}
	scopes := []bool{false, true}

	for _, r := range allRuntimes {
		rt := []string{r}
		add("model-ladder-user-"+r, "model-ladder", false, rt, "")
		add("model-ladder-user-"+r+"-custom", "model-ladder", false, rt,
			"--model "+r+":fast=custom-fast --model "+r+":deep=custom-deep --effort "+r+":balanced=high --review review-risk=deep --min-lines 200")
		add("model-ladder-user-"+r+"-components", "model-ladder", false, rt, "--component agents --component skill")
	}
	add("model-ladder-user-all", "model-ladder", false, allRuntimes, "")
	existing := add("model-ladder-user-claude-existing", "model-ladder", false, []string{"claude"}, "")
	existing.Seed = map[string]string{
		"HOME/.claude/CLAUDE.md":     "# My notes\n\nKeep this line.\n",
		"HOME/.claude/settings.json": "{\n  \"theme\": \"dark\"\n}\n",
		// A file agent-config takes over is backed up under a timestamped directory.
		"HOME/.claude/agents/ladder-read-fast.md": "my own read agent\n",
	}
	add("model-ladder-project-claude", "model-ladder", true, []string{"claude"}, "")

	for _, p := range scopes {
		for _, r := range allRuntimes {
			add("kaneo-"+scopeName(p)+"-"+r, "kaneo", p, []string{r}, "--url https://kaneo.example.com")
		}
	}
	add("kaneo-user-claude-no-url", "kaneo", false, []string{"claude"}, "")

	for _, item := range []string{"commit", "continue", "brief", "planning", "t3-code-integration"} {
		for _, p := range scopes {
			for _, r := range allRuntimes {
				add(item+"-"+scopeName(p)+"-"+r, item, p, []string{r}, "")
			}
		}
	}

	const figma = "figma-source-of-truth"
	for _, p := range scopes {
		for _, r := range allRuntimes {
			add(figma+"-"+scopeName(p)+"-"+r, figma, p, []string{r}, "")
		}
	}
	for _, p := range scopes {
		add(figma+"-"+scopeName(p)+"-claude-custom", figma, p, []string{"claude"},
			"--figma-design-led suggested --figma-frontend required --figma-backend off --figma-other off --figma-human-review design-led,frontend")
	}

	for _, item := range []string{"statusline", "bypass-permissions"} {
		add(item+"-user-claude", item, false, []string{"claude"}, "")
		add(item+"-user-codex", item, false, []string{"codex"}, "")
	}
	for _, r := range allRuntimes {
		add("fix-claude-code-permissions-user-"+r, "fix-claude-code-permissions", false, []string{r}, "")
	}
	return out
}
