package bypass_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/items/bypass"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const scenario = "bypass-permissions-user-claude"

func TestGoldenApplyReapplyUninstall(t *testing.T) {
	e := newEnv(t)
	cfg := cfgFor(bypass.ID, tiers.Claude)
	install(t, e, cfg)
	checkTree(t, e, scenario, "01-apply", nil)
	requireUnchanged(t, plan(t, e, cfg))
	install(t, e, cfg)
	checkTree(t, e, scenario, "02-reapply", nil)
	uninstall(t, e, catalog.EntryKey(bypass.ID, ""))
	checkTree(t, e, scenario, "08-uninstall", nil)
}

func TestUninstallRestoresSeededSettings(t *testing.T) {
	e := newEnv(t)
	settings := filepath.Join(e.a.Paths().ClaudeDir(), "settings.json")
	seed := "{\n  \"model\": \"opus\",\n  \"permissions\": {\n    \"defaultMode\": \"acceptEdits\",\n    \"allow\": [\"Bash(ls)\"]\n  },\n  \"theme\": \"dark\"\n}\n"
	write(t, settings, seed)
	install(t, e, cfgFor(bypass.ID, tiers.Claude))
	got := read(t, settings)
	if got == seed {
		t.Fatal("install left settings.json alone")
	}
	for _, want := range []string{`"defaultMode": "bypassPermissions"`, `"skipDangerousModePermissionPrompt": true`, `"allow"`, `"theme": "dark"`} {
		if !strings.Contains(got, want) {
			t.Errorf("settings.json lacks %s:\n%s", want, got)
		}
	}
	uninstall(t, e, catalog.EntryKey(bypass.ID, ""))
	if got := read(t, settings); got != seed {
		t.Errorf("uninstall left\n%s\nwant\n%s", got, seed)
	}
}

func TestItem(t *testing.T) {
	it, ok := catalog.Lookup(bypass.ID)
	if !ok {
		t.Fatal("not registered")
	}
	if !it.UserOnly || it.Title != "Bypass permissions by default" {
		t.Errorf("item = %+v", it)
	}
	if !it.Supports(tiers.Claude) || it.Supports(tiers.Codex) {
		t.Error("runtimes are not claude only")
	}
}
