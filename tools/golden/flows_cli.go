package main

// readOnlyCommands are the content commands recorded by content-empty and content-installed.
var readOnlyCommands = []struct{ slug, cmd string }{
	{"catalog", "catalog"}, {"catalog-json", "catalog --json"},
	{"status", "status"}, {"status-json", "status --json"},
	{"doctor", "doctor"}, {"doctor-json", "doctor --json"},
	{"config", "config"}, {"config-json", "config --json"},
}

// helpCommands lists every command and alias in src/cli.ts (SHORT_COMMANDS and the switch).
var helpCommands = []string{
	"install", "apply", "i", "uninstall", "catalog", "status", "doctor", "config",
	"delegate", "self-update", "update", "u", "fix-claude-code",
}

// badFlag is one invocation that exits non-zero without prior state; src names the test line.
type badFlag struct{ slug, cmd, src string }

var badFlags = []badFlag{
	{"install-no-yes", "install --runtime claude", "tests/cli.test.ts:70"},
	{"install-unknown-runtime", "install --runtime vim", "tests/cli.test.ts:77"},
	{"install-bad-model-no-runtime", "install --model claude:huge=x", "tests/cli.test.ts:78"},
	{"install-bad-model-tier", "install --runtime claude --model claude:huge=x", "tests/cli.test.ts:78"},
	{"unknown-command", "frobnicate", "tests/cli.test.ts:79"},
	{"no-args-no-tty", "", "tests/cli.test.ts:80"},
	{"install-nothing-saved", "install --yes", "tests/cli.test.ts:566"},
	{"ladder-refuses-project", "install model-ladder --project {home} --runtime claude", "tests/cli.test.ts:573"},
	{"ladder-refuses-url", "install model-ladder --url " + kaneoURL + " --runtime claude", "tests/cli.test.ts:576-583"},
	{"kaneo-needs-url", "install kaneo --runtime claude --yes", "tests/cli.test.ts:640"},
	{"install-unknown-item", "install nope --runtime claude", "tests/cli.test.ts:643"},
	{"url-without-item", "install --url " + kaneoURL + " --runtime claude", "tests/cli.test.ts:644"},
	{"uninstall-with-url", "uninstall kaneo --url " + kaneoURL, "tests/cli.test.ts:645"},
	{"kaneo-bad-url-scheme", "install kaneo --runtime claude --url ftp://x", "tests/cli.test.ts:646"},
	{"kaneo-ladder-flag", "install kaneo --url " + kaneoURL + " --min-lines 9", "tests/cli.test.ts:648"},
	{"kaneo-missing-project", "install kaneo --project {project}/missing --url " + kaneoURL, "tests/cli.test.ts:652"},
	{"bypass-refuses-project", "install bypass-permissions --project {home} --yes", "tests/cli.test.ts:807"},
	{"statusline-refuses-codex", "install statusline --runtime codex --yes", "tests/cli.test.ts:822"},
	{"statusline-refuses-project", "install statusline --project {home} --yes", "tests/cli.test.ts:825"},
	// Not from a test: parseArgs and misplaced-flag errors.
	{"install-unknown-flag", "install --bogus", "src/cli.ts parseArgs"},
	{"status-tier-flag", "status --tier fast", "src/cli.ts DELEGATE_ONLY"},
	{"install-binary-flag", "install --binary x", "src/cli.ts FIX_ONLY"},
	{"delegate-yes-flag", "delegate read --yes task", "src/cli.ts NOT_FOR_DELEGATE"},
}

func cliFlows() []Flow {
	g := groupCLI
	var out []Flow

	// m. Help and version text.
	m := newFlow(g, "help")
	for _, c := range []struct{ slug, cmd string }{
		{"help-long", "--help"}, {"help-short", "-h"}, {"version-long", "--version"},
		{"version-short", "-v"}, {"version-json", "--version --json"},
	} {
		m.add(c.slug, false, false, c.cmd)
	}
	for _, c := range helpCommands {
		m.add("help-"+c, false, false, c+" --help")
	}
	out = append(out, m.build())

	// n. Read-only commands with nothing installed.
	n := newFlow(g, "content-empty")
	for _, c := range readOnlyCommands {
		n.add(c.slug, false, false, c.cmd)
	}
	out = append(out, n.build())

	// o. The same after a ladder and a Kaneo install.
	o := newFlow(g, "content-installed").rt("claude")
	o.install("model-ladder", "").install("kaneo", "--url "+kaneoURL)
	for _, c := range readOnlyCommands {
		o.add(c.slug, false, false, c.cmd)
	}
	out = append(out, o.build())

	// p. Every stateless failing invocation; the last step's tree proves nothing was written.
	p := newFlow(g, "bad-flags")
	for i, c := range badFlags {
		p.add(c.slug, i == len(badFlags)-1, false, c.cmd)
		if c.cmd == "" {
			// No argv at all: a command that runs with no arguments, not a command-less step.
			p.f.Steps[len(p.f.Steps)-1].Args = []string{}
		}
	}
	out = append(out, p.build())

	// q. Stateful failures. Every other non-zero test in tests/cli.test.ts needs no state (see p).
	q1 := newFlow(g, "uninstall-edited-exit-3") // tests/cli.test.ts:83-92
	q1.add("install", true, false, "install --runtime claude --yes").
		add("edit", true, false, "", FlowEdit{Path: "HOME/.claude/agents/ladder-read-fast.md", Content: "edited\n"}).
		add("uninstall", true, false, "uninstall --yes").
		add("uninstall-force", true, false, "uninstall --yes --force")
	out = append(out, q1.build())

	q2 := newFlow(g, "uninstall-runtime-exit-3") // tests/cli.test.ts:551-563
	q2.add("install", true, false, "install --runtime claude --runtime codex --yes").
		add("edit", true, false, "", FlowEdit{Path: "HOME/.codex/agents/ladder-read-fast.toml", Content: "edited\n"}).
		add("uninstall-codex", true, false, "uninstall --runtime codex --yes").
		add("uninstall-codex-force", true, false, "uninstall --runtime codex --yes --force")
	out = append(out, q2.build())

	return out
}
