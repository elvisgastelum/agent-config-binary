package main

const (
	userClaudeMD = "# My notes\n\nKeep this line.\n"
	userAgentsMD = "# My agents\n\nKeep this agents line.\n"
)

const claudeJSONC = `// my claude settings
{
  /* keep my theme */
  "theme": "dark",
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [{ "type": "command", "command": "echo user-hook" }] },
    ],
  },
}
`

const opencodeJSONC = `// my opencode config
{
  "$schema": "https://opencode.ai/config.json",
  /* an existing MCP server */
  "mcp": {
    "mine": { "type": "remote", "url": "https://mine.example.com/mcp", },
  },
}
`

const codexConfigTOML = `# my codex config
model = "gpt-x"

[profiles.a]
model = "gpt-y"
`

func seededFlows() []Flow {
	grp := groupSeeded
	var out []Flow
	claude := func(name string) *flowBuilder { return newFlow(grp, name).rt("claude") }

	// a. Commented JSONC Claude settings at user scope.
	out = append(out, claude("seeded-jsonc-claude-settings").
		seed(file("HOME/.claude/settings.json", claudeJSONC), file("HOME/.claude/CLAUDE.md", userClaudeMD)).
		install("model-ladder", "").install("commit", "").reapply("commit", "").
		statusJSON().uninstall("commit").uninstall("model-ladder").build())

	// b. The same at project scope.
	out = append(out, claude("seeded-jsonc-project-claude-settings").project().
		seed(file("PROJECT/.claude/settings.json", claudeJSONC)).
		install("commit", "").reapply("commit", "").uninstall("commit").build())

	// c. Commented JSONC OpenCode config with an existing mcp entry.
	out = append(out, newFlow(grp, "seeded-jsonc-opencode").rt("opencode").
		seed(file("HOME/.config/opencode/opencode.jsonc", opencodeJSONC)).
		install("model-ladder", "").install("kaneo", "--url "+kaneoURL).reapply("kaneo", "--url "+kaneoURL).
		uninstall("kaneo").uninstall("model-ladder").build())

	// d. Dotfiles kept elsewhere and symlinked into ~/.claude.
	out = append(out, claude("seeded-symlinked-dotfiles").
		seed(
			file("HOME/dotfiles/claude/settings.json", "{\n  \"theme\": \"dark\"\n}\n"),
			file("HOME/dotfiles/claude/CLAUDE.md", userClaudeMD),
			dir("HOME/dotfiles/claude/skills"),
			link("HOME/.claude/settings.json", "../dotfiles/claude/settings.json"),
			link("HOME/.claude/CLAUDE.md", "{home}/dotfiles/claude/CLAUDE.md"),
			link("HOME/.claude/skills", "../dotfiles/claude/skills"),
		).
		install("model-ladder", "").install("commit", "").reapply("commit", "").
		uninstall("commit").uninstall("model-ladder").build())

	// e. Dangling links where the install writes.
	out = append(out, claude("seeded-broken-links").
		seed(
			link("HOME/.claude/skills/commit", "../../missing/commit"),
			link("HOME/.claude/CLAUDE.md", "missing-CLAUDE.md"),
			link("HOME/.claude/agents", "../nowhere"),
		).
		install("commit", "").statusJSON().uninstall("commit").build())

	// f. Files the user edited after the install.
	f := claude("seeded-user-edited")
	edits := []FlowEdit{
		{Path: "HOME/.claude/skills/commit/SKILL.md", Content: "\nmy own note\n", Append: true},
		{Path: "HOME/.claude/agents/commit-writer.md", Content: "\nmy own note\n", Append: true},
		{Path: "HOME/.claude/CLAUDE.md", Content: "\nuser line after block\n", Append: true},
	}
	f.install("commit", "").
		add("edit", true, false, "", edits...).
		status().statusJSON().
		// The reinstall backs up the edited copies and writes fresh ones.
		add("reinstall-commit", true, false, f.installCmd("commit", "")+" --json").
		add("edit-again", true, false, "",
					FlowEdit{Path: "HOME/.claude/skills/commit/SKILL.md", Content: "\nedited again\n", Append: true}).
		uninstall("commit"). // exits 3: the edited file is kept
		add("uninstall-commit-force", true, false, "uninstall commit --yes --force")
	out = append(out, f.build())

	// g. A foreign file the install backs up, and an older backup directory.
	g2 := claude("seeded-existing-backups").
		seed(
			file("HOME/.claude/skills/commit/SKILL.md", "my own commit skill\n"),
			file("HOME/.claude/agents/commit-writer.md", "my own commit writer\n"),
			file("HOME/.local/state/agent-config/backups/2025-01-01T00-00-00-000Z/old/file.txt", "old backup\n"),
		)
	g2.install("commit", "").reapply("commit", "").uninstall("commit").
		add("install-commit-again", true, false, g2.installCmd("commit", "")).
		add("uninstall-commit-again", true, false, g2.uninstallCmd("commit", ""))
	out = append(out, g2.build())

	return append(out, comboFlows()...)
}

func comboFlows() []Flow {
	g := groupSeeded
	var out []Flow
	url := "--url " + kaneoURL

	// h. Composer re-rendering at user scope.
	h := newFlow(g, "combo-t3-composed-user-claude").rt("claude")
	h.install("continue", "").install("brief", "").install("planning", "").install("kaneo", url).
		install("t3-code-integration", "").reapply("t3-code-integration", "").statusJSON().
		uninstall("t3-code-integration").reapply("continue", "").
		uninstall("continue").uninstall("brief").uninstall("planning").uninstall("kaneo")
	out = append(out, h.build())

	// i. t3-code-integration first, at project scope on Codex.
	i := newFlow(g, "combo-t3-first-project-codex").project().rt("codex")
	i.install("t3-code-integration", "").install("continue", "").install("brief", "").
		install("planning", "").install("kaneo", url).reapply("t3-code-integration", "").
		uninstall("t3-code-integration").statusJSON()
	out = append(out, i.build())

	// j. Figma tracks on, all off, partly back on.
	const figma = "figma-source-of-truth"
	const allOff = "--figma-design-led off --figma-frontend off --figma-backend off --figma-other off"
	const frontend = "--figma-frontend required"
	j := newFlow(g, "combo-figma-on-off").rt("claude")
	j.install("continue", "").install("brief", "").install("planning", "").
		add("install-figma-defaults", true, false, j.installCmd(figma, "")).
		add("install-figma-all-off", true, false, j.installCmd(figma, allOff)).
		add("install-figma-frontend-required", true, false, j.installCmd(figma, frontend)).
		add("reapply-figma-frontend-required", true, true, j.installCmd(figma, frontend)+" --json").
		uninstall(figma).uninstall("continue").uninstall("brief").uninstall("planning")
	out = append(out, j.build())

	// k. Shared CLAUDE.md, AGENTS.md and config.toml at user scope.
	k := newFlow(g, "combo-shared-files-user").rt("claude", "codex").
		seed(
			file("HOME/.claude/CLAUDE.md", userClaudeMD),
			file("HOME/.codex/AGENTS.md", userAgentsMD),
			file("HOME/.codex/config.toml", codexConfigTOML),
		)
	k.install("model-ladder", "").install("kaneo", url).install("commit", "").install("planning", "").
		install("t3-code-integration", "").reapply("kaneo", url).uninstall("kaneo").uninstall("commit").
		statusJSON().uninstall("planning").uninstall("t3-code-integration").uninstall("model-ladder")
	out = append(out, k.build())

	// l. Shared files at project scope on every runtime.
	l := newFlow(g, "combo-shared-files-project").project().rt(allRuntimes...)
	l.install("kaneo", url).install("commit", "").install("planning", "").install("t3-code-integration", "").
		reapply("commit", "").uninstall("commit").uninstall("t3-code-integration").
		uninstall("kaneo").uninstall("planning")
	out = append(out, l.build())

	return out
}
