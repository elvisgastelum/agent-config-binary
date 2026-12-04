package macfixskill_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/items/macfixskill"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const skillSHA = "25f3b052fbc9988f06bb04b6cbbdfd17321bc060dab326e8dce49f9e28c9f73b"

func TestGoldenApplyReapplyUninstall(t *testing.T) {
	for _, rt := range tiers.Runtimes {
		scenario := "fix-claude-code-permissions-user-" + string(rt)
		t.Run(scenario, func(t *testing.T) {
			e := newEnv(t)
			cfg := cfgFor(macfixskill.ID, rt)
			install(t, e, cfg)
			checkTree(t, e, scenario, "01-apply", nil)
			requireUnchanged(t, plan(t, e, cfg))
			install(t, e, cfg)
			checkTree(t, e, scenario, "02-reapply", nil)
			uninstall(t, e, catalog.EntryKey(macfixskill.ID, ""))
			checkTree(t, e, scenario, "08-uninstall", nil)
		})
	}
}

func TestSkillMarkdownMatchesGolden(t *testing.T) {
	if got, want := macfixskill.SkillMarkdown(), blob(t, skillSHA, ""); got != want {
		t.Errorf("SkillMarkdown differs from the golden blob %s", skillSHA)
	}
}

func skillPaths(e *env) map[tiers.Runtime]string {
	out := map[tiers.Runtime]string{}
	for _, rt := range tiers.Runtimes {
		out[rt] = filepath.Join(catalog.LayoutFor(e.a.Paths(), rt, "").Skills, macfixskill.Skill, "SKILL.md")
	}
	return out
}

func TestInstallEveryRuntimeThenUninstall(t *testing.T) {
	e := newEnv(t)
	install(t, e, cfgFor(macfixskill.ID, tiers.Runtimes...))
	for rt, p := range skillPaths(e) {
		text := read(t, p)
		for _, want := range []string{"name: " + macfixskill.ID, "agent-config fix-claude-code diagnose"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s skill lacks %q", rt, want)
			}
		}
	}
	uninstall(t, e, catalog.EntryKey(macfixskill.ID, ""))
	for rt, p := range skillPaths(e) {
		if exists(p) {
			t.Errorf("%s skill remains", rt)
		}
	}
}

func TestSkillKeepsPasswordOutOfChat(t *testing.T) {
	e := newEnv(t)
	install(t, e, cfgFor(macfixskill.ID, tiers.Claude))
	text := read(t, skillPaths(e)[tiers.Claude])
	for _, want := range []string{
		"Never ask for it in chat",
		"## In T3 Code",
		"Only when the `t3-code` MCP tools are available",
		"`delivery:\"file\"`",
		"--password-file <path>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("skill lacks %q", want)
		}
	}
}

func TestItem(t *testing.T) {
	it, ok := catalog.Lookup(macfixskill.ID)
	if !ok {
		t.Fatal("not registered")
	}
	if !it.UserOnly || it.Title != "Fix Claude Code Permissions (MacOS)" {
		t.Errorf("item = %+v", it)
	}
	if it.Title != macfixskill.Title || macfixskill.Skill != macfixskill.ID || macfixskill.FixCommand != "fix-claude-code" {
		t.Error("constants changed")
	}
}

func TestOutputs(t *testing.T) {
	if err := content.CheckOutputs("macfixskill", macfixskill.Outputs()); err != nil {
		t.Fatal(err)
	}
}
