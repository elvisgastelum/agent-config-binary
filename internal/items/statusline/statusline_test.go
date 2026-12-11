package statusline_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/statusline"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const scenario = "statusline-user-claude"

// jsonString is the JSON encoding of s, without HTML escaping.
func jsonString(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// shimRewrite swaps the golden's statusline.sh command for the shim command.
func shimRewrite(t *testing.T, e *env) func(rel, text string) string {
	cmd := jsonString(t, hookcmd.StatusLineCommand(hookcmd.ShimPath(e.a.Paths())))
	old := jsonString(t, `bash "`+e.home+`/.claude/statusline.sh"`)
	return func(_, text string) string {
		if !strings.Contains(text, old) {
			t.Fatalf("golden lacks %s", old)
		}
		return strings.ReplaceAll(text, old, cmd)
	}
}

func shimRel(e *env) string {
	rel, err := filepath.Rel(e.home, hookcmd.ShimPath(e.a.Paths()))
	if err != nil {
		panic(err)
	}
	return filepath.ToSlash(rel)
}

func TestGoldenApplyReapplyUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the golden statusline command (`bash \"<home>/.claude/statusline.sh\"`) cannot be matched against a Windows home with backslashes and the shim launcher is an .exe")
	}
	e := newEnv(t)
	cfg := cfgFor(statusline.ID, tiers.Claude)
	shim := hookcmd.ShimPath(e.a.Paths())
	install(t, e, cfg)
	// The golden's statusline.sh is not planned; the shim is the one extra file.
	check := func(step string) {
		t.Helper()
		checkTree(t, e, scenario, step, shimRewrite(t, e), shimRel(e), ".claude/statusline.sh")
		if exists(filepath.Join(e.a.Paths().ClaudeDir(), "statusline.sh")) {
			t.Error("statusline.sh was written")
		}
		if runtime.GOOS == "windows" {
			return
		}
		info, err := os.Stat(shim)
		if err != nil {
			t.Fatalf("shim: %v", err)
		}
		if info.Mode()&0o111 == 0 {
			t.Errorf("shim mode = %s, not executable", info.Mode())
		}
	}
	check("01-apply")
	requireUnchanged(t, plan(t, e, cfg))
	install(t, e, cfg)
	check("02-reapply")
	uninstall(t, e, catalog.EntryKey(statusline.ID, ""))
	checkTree(t, e, scenario, "08-uninstall", nil)
	if exists(shim) {
		t.Error("shim remains after uninstall")
	}
}

func TestUninstallRestoresSeededSettings(t *testing.T) {
	e := newEnv(t)
	settings := filepath.Join(e.a.Paths().ClaudeDir(), "settings.json")
	seed := "{\"model\":\"x\",\"statusLine\":{\"padding\":2,\"command\":\"old\",\"type\":\"command\"},\"z\":1}\n"
	write(t, settings, seed)
	install(t, e, cfgFor(statusline.ID, tiers.Claude))
	got := read(t, settings)
	if !strings.Contains(got, jsonString(t, hookcmd.StatusLineCommand(hookcmd.ShimPath(e.a.Paths())))) {
		t.Errorf("settings.json lacks the shim command:\n%s", got)
	}
	uninstall(t, e, catalog.EntryKey(statusline.ID, ""))
	// The TypeScript CLI restores the replaced object with its own indentation, so the bytes
	// are the same JSON but not the compact seed (checked against 0.26: same output).
	restored := "{\"model\":\"x\",\"statusLine\":{\n        \"padding\": 2,\n        \"command\": \"old\",\n        \"type\": \"command\"\n    },\"z\":1}\n"
	if got := read(t, settings); got != restored {
		t.Errorf("uninstall left\n%s\nwant\n%s", got, restored)
	}
}

func TestShimStaysWhileInstalledAndIsPrunedAfter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the shim is not written on windows")
	}
	e := newEnv(t)
	cfg := cfgFor(statusline.ID, tiers.Claude)
	shim := hookcmd.ShimPath(e.a.Paths())
	install(t, e, cfg)
	if !exists(shim) {
		t.Fatal("shim missing after install")
	}
	p := plan(t, e, cfg)
	for _, o := range p.Ops {
		if o.Action == ops.ActionRemove {
			t.Errorf("hook-free plan removes %s", o.Op.Label)
		}
	}
	requireUnchanged(t, p)
	install(t, e, cfg)
	if !exists(shim) {
		t.Error("shim pruned while statusline is installed")
	}
	uninstall(t, e, catalog.EntryKey(statusline.ID, ""))
	if exists(shim) {
		t.Error("shim not pruned after statusline uninstall")
	}
}

func TestItem(t *testing.T) {
	it, ok := catalog.Lookup(statusline.ID)
	if !ok {
		t.Fatal("not registered")
	}
	if !it.UserOnly || it.Title != "Status line" {
		t.Errorf("item = %+v", it)
	}
	if !it.Supports(tiers.Claude) || it.Supports(tiers.Codex) {
		t.Error("runtimes are not claude only")
	}
}
