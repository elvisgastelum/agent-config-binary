package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/elvisgastelum/agent-config/internal/items/all"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// sandbox points the process environment at a fresh home and returns it.
func sandbox(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("NO_COLOR", "1")
	t.Setenv("PATH", t.TempDir())
	for _, k := range []string{
		"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME",
		"PI_CODING_AGENT_DIR", "OPENCODE_CONFIG_DIR", "FORCE_COLOR", "TERM",
	} {
		t.Setenv(k, "")
	}
	return home
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// runWant runs the command and fails unless it exits with want.
func runWant(t *testing.T, want int, args ...string) (string, string) {
	t.Helper()
	code, out, errs := run(args...)
	if code != want {
		t.Fatalf("%v: code = %d, want %d\nstdout:\n%s\nstderr:\n%s", args, code, want, out, errs)
	}
	return out, errs
}

// savedCatalog is the catalog array of the saved config.
func savedCatalog(t *testing.T, home string) []map[string]any {
	t.Helper()
	var cfg struct {
		Catalog []map[string]any `json:"catalog"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(home, ".config/agent-config/config.json"))), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.Catalog
}

type planDoc struct {
	Plan []struct {
		Runtime, Component, Item, Label, Path, Action, Reason string
	} `json:"plan"`
	Applied bool     `json:"applied"`
	Notes   []string `json:"notes"`
	Errors  []any    `json:"errors"`
}

func parsePlan(t *testing.T, out string) planDoc {
	t.Helper()
	var d planDoc
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	return d
}

func TestInstallAliasIsInstall(t *testing.T) {
	home := sandbox(t)
	plan, _ := runWant(t, 0, "i", "--runtime", "codex", "--dry-run", "--json")
	again, _ := runWant(t, 0, "install", "--runtime", "codex", "--dry-run", "--json")
	if plan != again {
		t.Errorf("i and install differ:\n%s\n%s", plan, again)
	}
	runWant(t, 0, "apply", "kaneo", "--runtime", "claude", "--url", "https://k.example.com", "--yes")
	if !exists(filepath.Join(home, ".claude/skills/kaneo-work-tracking/SKILL.md")) {
		t.Error("kaneo skill not installed")
	}
}

func TestInstallUninstallRoundTripJSON(t *testing.T) {
	home := sandbox(t)
	out, _ := runWant(t, 0, "install", "--runtime", "claude", "--model", "claude:deep=claude-opus-5-5", "--yes", "--json")
	d := parsePlan(t, out)
	if !d.Applied || len(d.Plan) == 0 || d.Notes == nil || d.Errors == nil {
		t.Errorf("applied doc = %+v", d)
	}
	if !strings.Contains(out, "\n  \"plan\": [\n    {\n      \"runtime\": \"claude\",\n      \"component\": ") {
		t.Errorf("unexpected JSON layout:\n%s", out[:200])
	}
	if !strings.Contains(readFile(t, filepath.Join(home, ".claude/agents/ladder-read-deep.md")), "model: claude-opus-5-5") {
		t.Error("model flag not applied")
	}
	cat := savedCatalog(t, home)
	if len(cat) != 1 || cat[0]["item"] != "model-ladder" {
		t.Errorf("catalog = %v", cat)
	}

	out, _ = runWant(t, 0, "uninstall", "--yes", "--json")
	var removed struct {
		Results []struct{ Path, Label, Outcome string } `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &removed); err != nil || len(removed.Results) == 0 {
		t.Fatalf("results = %v, %v", removed, err)
	}
	if exists(filepath.Join(home, ".claude/agents/ladder-read-deep.md")) {
		t.Error("agent file left behind")
	}
}

func TestInstallDryRunWritesNothing(t *testing.T) {
	home := sandbox(t)
	out, _ := runWant(t, 0, "install", "--runtime", "codex", "--dry-run")
	if !strings.Contains(out, "ladder-read-fast") || !strings.Contains(out, "\n\n") || !strings.HasSuffix(out, " change(s) (dry run).\n") {
		t.Errorf("stdout = %s", out)
	}
	if !strings.HasPrefix(out, "Codex\n  create    ") {
		t.Errorf("plan layout: %q", out[:60])
	}
	if exists(filepath.Join(home, ".codex")) || exists(filepath.Join(home, ".config/agent-config/config.json")) {
		t.Error("dry run wrote files")
	}
}

func TestInstallRefusesWithoutYes(t *testing.T) {
	home := sandbox(t)
	_, errs := runWant(t, 2, "install", "--runtime", "claude")
	if !strings.Contains(errs, "\n\nerror: refusing to apply without --yes outside a terminal.\n") || !strings.HasPrefix(errs, "Claude Code\n") {
		t.Errorf("stderr = %s", errs)
	}
	if exists(filepath.Join(home, ".claude")) {
		t.Error("refused install wrote files")
	}
}

func TestInstallUsageErrors(t *testing.T) {
	sandbox(t)
	for _, args := range [][]string{
		{"install", "--runtime", "vim"},
		{"install", "--model", "claude:huge=x"},
		{"install", "--model", "nonsense"},
		{"install", "--effort", "claude:fast=max"},
		{"install", "--review", "review-risk=slow"},
		{"install", "--min-lines", "0"},
		{"install", "--component", "bogus"},
		{"frobnicate"},
		{},
	} {
		code, _, errs := run(args...)
		if code != ExitUsage {
			t.Errorf("%v: code = %d", args, code)
		}
		if len(args) > 0 && !strings.HasPrefix(errs, "error: ") {
			t.Errorf("%v: stderr = %q", args, errs)
		}
	}
	_, errs := runWant(t, 2, "install", "--bogus")
	want := "error: Unknown option '--bogus'. To specify a positional argument starting with a '-', place it at the end of the command after '--', as in '-- \"--bogus\"\n" +
		"A task that starts with - goes after --, e.g. agent-config delegate read -- \"- item\".\n" +
		"Run agent-config --help for usage.\n"
	if errs != want {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "--runtime", "claude", "--url", "https://kaneo.example.com")
	if errs != "error: --url only applies to install (or apply) <item>\nRun agent-config --help for usage.\n" {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "--binary", "x")
	if !strings.HasPrefix(errs, "error: --binary only applies to fix-claude-code\n") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "--tier", "fast")
	if !strings.HasPrefix(errs, "error: --tier only applies to delegate\n") {
		t.Errorf("stderr = %q", errs)
	}
}

func TestInstallKaneoRoundTrip(t *testing.T) {
	home := sandbox(t)
	args := []string{"install", "kaneo", "--runtime", "claude", "--url", "https://k.example.com/"}
	out, _ := runWant(t, 0, append(args, "--dry-run")...)
	if !strings.Contains(out, "kaneo skill kaneo-work-tracking") || exists(filepath.Join(home, ".claude")) {
		t.Errorf("dry run: %s", out)
	}
	out, _ = runWant(t, 0, append(args, "--yes", "--json")...)
	if !parsePlan(t, out).Applied {
		t.Error("not applied")
	}
	if !strings.Contains(readFile(t, filepath.Join(home, ".claude/skills/kaneo-work-tracking/SKILL.md")), "kaneo-scribe") {
		t.Error("skill lacks kaneo-scribe")
	}
	var mcp struct {
		McpServers map[string]struct{ URL string } `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(home, ".claude.json"))), &mcp); err != nil {
		t.Fatal(err)
	}
	if got := mcp.McpServers["kaneo"].URL; got != "https://k.example.com/api/mcp" {
		t.Errorf("mcp url = %q", got)
	}
	if exists(filepath.Join(home, ".claude/agents/ladder-read-fast.md")) {
		t.Error("the ladder was installed along with kaneo")
	}
	cat := savedCatalog(t, home)
	settings, _ := cat[0]["settings"].(map[string]any)
	if len(cat) != 1 || settings["url"] != "https://k.example.com" {
		t.Errorf("catalog = %v", cat)
	}
	// Re-running reuses the saved URL and changes nothing.
	out, _ = runWant(t, 0, "install", "kaneo", "--yes", "--json")
	if parsePlan(t, out).Applied {
		t.Error("repeat applied changes")
	}
	runWant(t, 0, "uninstall", "kaneo", "--yes", "--json")
	if exists(filepath.Join(home, ".claude/skills/kaneo-work-tracking/SKILL.md")) || exists(filepath.Join(home, ".claude.json")) {
		t.Error("kaneo files left behind")
	}
	if cat := savedCatalog(t, home); len(cat) != 0 {
		t.Errorf("catalog = %v", cat)
	}
}

func TestInstallKaneoNeedsURLAndWarnsOnHTTP(t *testing.T) {
	sandbox(t)
	_, errs := runWant(t, 2, "install", "kaneo", "--runtime", "claude", "--yes")
	if !strings.HasPrefix(errs, "error: kaneo needs --url <") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 0, "install", "kaneo", "--runtime", "claude", "--url", "http://k.example.com", "--dry-run")
	if !strings.Contains(errs, "agent-config: warning: ") || !strings.Contains(errs, "not https") {
		t.Errorf("stderr = %q", errs)
	}
}

func TestInstallModelLadderOnlyKeepsKaneo(t *testing.T) {
	home := sandbox(t)
	runWant(t, 0, "install", "kaneo", "--runtime", "claude", "--url", "https://k.example.com", "--yes")
	out, _ := runWant(t, 0, "install", "model-ladder", "--runtime", "claude", "--model", "claude:deep=claude-opus-5-5", "--yes", "--json")
	for _, p := range parsePlan(t, out).Plan {
		if p.Item != "model-ladder@user" && !strings.Contains(p.Label, "hook shim") {
			t.Errorf("plan has %s", p.Item)
		}
	}
	runWant(t, 0, "uninstall", "model-ladder", "--yes")
	if exists(filepath.Join(home, ".claude/agents/ladder-read-fast.md")) || !exists(filepath.Join(home, ".claude/skills/kaneo-work-tracking/SKILL.md")) {
		t.Error("uninstall model-ladder touched the wrong item")
	}
	cat := savedCatalog(t, home)
	if len(cat) != 1 || cat[0]["item"] != "kaneo" {
		t.Errorf("catalog = %v", cat)
	}
}

func TestBareInstallPlansLadderFirst(t *testing.T) {
	sandbox(t)
	runWant(t, 0, "install", "kaneo", "--runtime", "claude", "--url", "https://k.example.com", "--yes")
	runWant(t, 0, "install", "model-ladder", "--runtime", "claude", "--yes")
	out, _ := runWant(t, 0, "install", "--dry-run", "--json")
	plan := parsePlan(t, out).Plan
	firstKaneo := -1
	for i, p := range plan {
		if p.Item == "kaneo@user" {
			firstKaneo = i
			break
		}
	}
	if plan[0].Item != "model-ladder@user" || firstKaneo <= 0 {
		t.Fatalf("order: first=%s kaneo at %d", plan[0].Item, firstKaneo)
	}
	for _, p := range plan[firstKaneo:] {
		if p.Item != "kaneo@user" {
			t.Errorf("%s after kaneo", p.Item)
		}
	}
}

func TestBareInstallNothingSaved(t *testing.T) {
	home := sandbox(t)
	_, errs := runWant(t, 2, "install", "--yes")
	if !strings.Contains(errs, "agent-config install model-ladder") || !strings.HasSuffix(errs, "Run agent-config --help for usage.\n") {
		t.Errorf("stderr = %q", errs)
	}
	if exists(filepath.Join(home, ".claude")) {
		t.Error("wrote files")
	}
}

func TestLadderRefusesProjectAndURL(t *testing.T) {
	home := sandbox(t)
	_, errs := runWant(t, 2, "install", "model-ladder", "--project", home, "--runtime", "claude")
	if !strings.Contains(errs, "user scope only") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "model-ladder", "--url", "https://k.example.com", "--runtime", "claude")
	if !strings.Contains(errs, "--url does not apply to model-ladder") {
		t.Errorf("stderr = %q", errs)
	}
	if exists(filepath.Join(home, ".config/agent-config/config.json")) {
		t.Error("config saved after a refusal")
	}
}

func TestCatalogUsageErrors(t *testing.T) {
	home := sandbox(t)
	_, errs := runWant(t, 2, "install", "nope", "--runtime", "claude")
	if !strings.Contains(errs, `unknown catalog item "nope"; available: `) {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "kaneo", "--runtime", "claude", "--url", "ftp://x")
	if !strings.Contains(errs, "--url expects a value like ") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "kaneo", "--model", "claude:fast=x")
	if !strings.Contains(errs, "--model configures the model ladder; run `agent-config install model-ladder`") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "kaneo", "--project", filepath.Join(home, "missing"), "--runtime", "claude")
	if !strings.Contains(errs, "is not a directory") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "bypass-permissions", "--project", home, "--runtime", "claude")
	if !strings.Contains(errs, "installs at user scope only; drop --project") {
		t.Errorf("stderr = %q", errs)
	}
	_, errs = runWant(t, 2, "install", "statusline", "--runtime", "codex")
	if !strings.Contains(errs, "statusline supports only claude") {
		t.Errorf("stderr = %q", errs)
	}
}

func TestInstallKaneoProjectReusesUserURL(t *testing.T) {
	home := sandbox(t)
	repo := t.TempDir()
	runWant(t, 0, "install", "kaneo", "--runtime", "claude", "--url", "https://k.example.com", "--yes")
	runWant(t, 0, "install", "kaneo", "--project", repo, "--runtime", "claude", "--yes")
	if !exists(filepath.Join(repo, ".claude/skills/kaneo-work-tracking/SKILL.md")) {
		t.Error("project copy missing")
	}
	var found bool
	for _, e := range savedCatalog(t, home) {
		if e["project"] == repo {
			found = true
			if s, _ := e["settings"].(map[string]any); s["url"] != "https://k.example.com" {
				t.Errorf("settings = %v", s)
			}
		}
	}
	if !found {
		t.Error("project entry not saved")
	}
}

func TestInstallZeroChangesIsNotApplied(t *testing.T) {
	sandbox(t)
	runWant(t, 0, "install", "commit", "--runtime", "claude", "--yes")
	out, _ := runWant(t, 0, "install", "commit", "--runtime", "claude", "--yes")
	if !strings.HasSuffix(out, "0 change(s).\n") {
		t.Errorf("stdout = %q", out[len(out)-40:])
	}
}

func TestInstallReplacesExistingFileAndReports(t *testing.T) {
	home := sandbox(t)
	skill := filepath.Join(home, ".claude/skills/commit/SKILL.md")
	writeFile(t, skill, "old\n")
	out, _ := runWant(t, 0, "install", "commit", "--runtime", "claude", "--yes")
	if !strings.Contains(out, "\nApplied ") || !strings.Contains(out, " change(s). Restart running agent sessions to load them.\n") {
		t.Errorf("stdout tail: %q", out[len(out)-120:])
	}
	if !strings.Contains(out, "  update    commit skill commit ~/.claude/skills/commit/SKILL.md\n") {
		t.Errorf("no update line in:\n%s", out)
	}
}

func TestHookFailsClosed(t *testing.T) {
	home := sandbox(t)
	for name, want := range map[string]string{
		"brief-guard":    "error: agi hook brief-guard is not implemented in this build\n",
		"planning-guard": "error: agi hook planning-guard is not implemented in this build\n",
		"commit-guard":   "error: agi hook commit-guard is not implemented in this build\n",
		"whatever":       "error: unknown hook \"whatever\" (known: brief-guard, commit-guard, planning-guard, read-guard)\n",
	} {
		withStdin(t, "{}")
		if _, errs := runWant(t, 2, "hook", name); errs != want {
			t.Errorf("%s: stderr = %q", name, errs)
		}
	}
	runWant(t, 2, "hook")
	// read-guard runs and fails open: no input, no decision, exit 0.
	withStdin(t, "")
	if out, errs := runWant(t, 0, "hook", "read-guard"); out != "" || errs != "" {
		t.Errorf("read-guard on empty stdin: stdout %q stderr %q", out, errs)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("agi hook wrote under HOME: %v", entries)
	}
}

func removeAll(path string) error { return os.RemoveAll(path) }

func TestUnchangedHookShimIsHidden(t *testing.T) {
	sandbox(t)
	runWant(t, 0, "install", "model-ladder", "--runtime", "claude", "--yes")
	runWant(t, 0, "install", "kaneo", "--runtime", "claude", "--url", "https://k.example.com", "--yes")
	// Kaneo has no hook entry: its unchanged re-plan shows no shim line, in text or JSON.
	out, _ := runWant(t, 0, "install", "kaneo", "--dry-run")
	if strings.Contains(out, "hook shim") {
		t.Errorf("text shows the shim:\n%s", out)
	}
	out, _ = runWant(t, 0, "install", "kaneo", "--dry-run", "--json")
	if strings.Contains(out, "agi-hook-shim") || strings.Contains(out, "hook shim") {
		t.Errorf("json shows the shim:\n%s", out)
	}
	// The ladder has a hook entry, so its unchanged shim stays.
	out, _ = runWant(t, 0, "install", "model-ladder", "--dry-run")
	if !strings.Contains(out, "unchanged hook shim") {
		t.Errorf("shim hidden alongside a hook entry:\n%s", out)
	}
}

func TestVersionFlagAfterCommand(t *testing.T) {
	sandbox(t)
	for _, args := range [][]string{{"install", "--version"}, {"uninstall", "-v"}, {"install", "--version", "--yes"}} {
		out, _ := runWant(t, 0, args...)
		if out != version.Version+"\n" {
			t.Errorf("%v: stdout = %q", args, out)
		}
	}
	out, _ := runWant(t, 0, "install", "--version", "--json")
	if out != "{\n  \"version\": \""+version.Version+"\"\n}\n" {
		t.Errorf("stdout = %q", out)
	}
}

func TestMinLinesAcceptsJavaScriptNumbers(t *testing.T) {
	for raw, want := range map[string]int{"0x10": 16, "0b11": 3, "0o7": 7, " 42\n": 42, "1e3": 1000, "5.0": 5} {
		if got, ok := positiveInt(raw); !ok || got != want {
			t.Errorf("positiveInt(%q) = %d, %v; want %d", raw, got, ok, want)
		}
	}
	for _, raw := range []string{"", "0", "-3", "1.5", "0x", "0xg", "abc", "-0x10", "Infinity"} {
		if got, ok := positiveInt(raw); ok {
			t.Errorf("positiveInt(%q) = %d, want rejection", raw, got)
		}
	}
}

func TestBooleanFlagRefusesValue(t *testing.T) {
	sandbox(t)
	for args, want := range map[string]string{
		"--yes=false": "Option '-y, --yes' does not take an argument",
		"--dry-run=1": "Option '--dry-run' does not take an argument",
		"--json=true": "Option '--json' does not take an argument",
	} {
		_, errs := runWant(t, 2, "install", args)
		if errs != "error: "+want+"\n"+parseArgsHint+"\nRun agent-config --help for usage.\n" {
			t.Errorf("%s: stderr = %q", args, errs)
		}
	}
}
