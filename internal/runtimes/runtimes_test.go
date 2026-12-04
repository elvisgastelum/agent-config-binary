package runtimes_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/runtimes"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func ctxFor(t *testing.T, mutate func(*config.Config)) (catalog.Context, string) {
	t.Helper()
	home := t.TempDir()
	cfg := config.Default()
	if mutate != nil {
		mutate(&cfg)
	}
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	return catalog.Context{Config: cfg, Paths: p}, home
}

func opsFor(ctx catalog.Context, rt tiers.Runtime) []manifest.Op {
	return runtimes.Ops(ctx, config.Entry{Item: config.LadderItem}, rt)
}

func labels(list []manifest.Op) []string {
	var out []string
	for _, op := range list {
		out = append(out, string(op.Kind)+" "+op.Label)
	}
	return out
}

func byComponent(list []manifest.Op, component string) []manifest.Op {
	var out []manifest.Op
	for _, op := range list {
		if op.Component == component {
			out = append(out, op)
		}
	}
	return out
}

func TestTomlMultiline(t *testing.T) {
	got := catalog.TomlMultiline("a\\b \"\"\" c\r\x01\td")
	want := "\"\"\"\na\\\\b \"\"\\\" c\\r\\u0001\td\"\"\""
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestComponents(t *testing.T) {
	want := map[tiers.Runtime][]string{
		tiers.Claude:   {"agents", "skill", "instructions", "read-guard", "review-models"},
		tiers.OpenCode: {"agents", "skill", "instructions", "review-models"},
		tiers.Codex:    {"agents", "skill", "instructions"},
		tiers.Pi:       {"agents", "skill", "instructions", "review-models"},
	}
	for rt, comps := range want {
		if !slices.Equal(runtimes.Components[rt], comps) {
			t.Errorf("%s components = %v, want %v", rt, runtimes.Components[rt], comps)
		}
	}
	for _, c := range config.Components {
		if !slices.Contains(runtimes.Components[tiers.Claude], c) {
			t.Errorf("claude lacks component %s", c)
		}
	}
}

func TestItem(t *testing.T) {
	it, ok := catalog.Lookup(config.LadderItem)
	if !ok {
		t.Fatal("model-ladder is not registered")
	}
	if it.Title != "Model ladder" || !it.UserOnly || len(it.Settings) != 0 || it.Ops == nil {
		t.Errorf("item = %+v", it)
	}
	if !strings.HasPrefix(it.Description, "Route reads and edits to the cheapest capable model (fast → balanced → deep)") {
		t.Errorf("description = %q", it.Description)
	}
	if catalog.Items()[0].ID != config.LadderItem {
		t.Errorf("first catalog item = %s", catalog.Items()[0].ID)
	}
}

func TestClaudeOpsOrderAndLabels(t *testing.T) {
	ctx, home := ctxFor(t, nil)
	list := opsFor(ctx, tiers.Claude)
	got := labels(list)
	// 21 agents + orchestrator, skill, instructions, 2 read-guard ops, 5 review models.
	if len(got) != 21+1+1+1+2+5 {
		t.Fatalf("%d ops: %v", len(got), got)
	}
	wantHead := []string{
		"file ladder-read-fast (claude-haiku-5-5)",
		"file ladder-read-balanced (claude-sonnet-5-5)",
		"file ladder-read-deep (claude-opus-5-5)",
		"file ladder-explorer-fast (claude-haiku-5-5)",
	}
	if !slices.Equal(got[:4], wantHead) {
		t.Errorf("head = %v", got[:4])
	}
	tail := []string{
		"file ladder-orchestrator (claude-opus-5-5)",
		"file skill model-ladder",
		"block instructions block",
		"json-hook PreToolUse hook (Read|Bash)",
		"json-set env AGENT_CONFIG_MIN_LINES=350",
		"frontmatter review-risk → balanced (claude-sonnet-5-5)",
		"frontmatter review-resilience → balanced (claude-sonnet-5-5)",
		"frontmatter review-readability → fast (claude-haiku-5-5)",
		"frontmatter review-reliability → balanced (claude-sonnet-5-5)",
		"frontmatter review-refuter → balanced (claude-sonnet-5-5)",
	}
	if !slices.Equal(got[21:], tail) {
		t.Errorf("tail = %v", got[21:])
	}
	claude := filepath.Join(home, ".claude")
	if list[0].Path != filepath.Join(claude, "agents", "ladder-read-fast.md") || list[0].Runtime != tiers.Claude || list[0].Component != "agents" {
		t.Errorf("first op = %+v", list[0])
	}
	if p := list[22].Path; p != filepath.Join(claude, "skills", "model-ladder", "SKILL.md") {
		t.Errorf("skill path = %s", p)
	}
	if p := list[23].Path; p != filepath.Join(claude, "CLAUDE.md") {
		t.Errorf("instructions path = %s", p)
	}
}

func TestReadGuardUsesTheShimNotAScript(t *testing.T) {
	ctx, home := ctxFor(t, nil)
	guard := byComponent(opsFor(ctx, tiers.Claude), "read-guard")
	if len(guard) != 2 {
		t.Fatalf("read-guard ops = %v", labels(guard))
	}
	for _, op := range guard {
		if op.Kind == manifest.KindFile {
			t.Errorf("read-guard writes a file: %s", op.Path)
		}
		if op.Path != filepath.Join(home, ".claude", "settings.json") {
			t.Errorf("path = %s", op.Path)
		}
	}
	hook := guard[0]
	if hook.Kind != manifest.KindJSONHook || hook.Event != "PreToolUse" || hook.Matcher != "Read|Bash" {
		t.Errorf("hook = %+v", hook)
	}
	if hook.Command != hookcmd.ShimPath(ctx.Paths) || !slices.Equal(hook.Args, []string{"hook", "read-guard"}) || hook.OnFailure != "block" {
		t.Errorf("hook command = %q %v %q", hook.Command, hook.Args, hook.OnFailure)
	}
	env := guard[1]
	if env.Kind != manifest.KindJSONSet || !slices.Equal(env.Pointer, []string{"env", "AGENT_CONFIG_MIN_LINES"}) ||
		env.Value == nil || env.Value.Str != "350" || env.RequireParent {
		t.Errorf("env = %+v", env)
	}
}

func TestMinLinesFlowsIntoOpsAndTexts(t *testing.T) {
	ctx, _ := ctxFor(t, func(c *config.Config) { c.MinLines = 120 })
	list := opsFor(ctx, tiers.Claude)
	env := byComponent(list, "read-guard")[1]
	if env.Value.Str != "120" || env.Label != "env AGENT_CONFIG_MIN_LINES=120" {
		t.Errorf("env = %+v", env)
	}
	if !strings.Contains(byComponent(list, "skill")[0].Content, "120") {
		t.Error("skill does not carry minLines")
	}
}

func TestComponentFiltering(t *testing.T) {
	ctx, _ := ctxFor(t, func(c *config.Config) { c.Components = []string{"skill", "read-guard", "review-models"} })
	if got := labels(opsFor(ctx, tiers.Codex)); !slices.Equal(got, []string{"file skill model-ladder"}) {
		t.Errorf("codex ops = %v", got)
	}
	opencode := opsFor(ctx, tiers.OpenCode)
	if len(byComponent(opencode, "read-guard")) != 0 || len(byComponent(opencode, "skill")) != 1 || len(byComponent(opencode, "review-models")) != 5 {
		t.Errorf("opencode ops = %v", labels(opencode))
	}
	none, _ := ctxFor(t, func(c *config.Config) { c.Components = []string{} })
	if got := opsFor(none, tiers.Claude); len(got) != 0 {
		t.Errorf("no components planned %v", labels(got))
	}
}

func TestCodexAgentFiles(t *testing.T) {
	ctx, home := ctxFor(t, nil)
	list := opsFor(ctx, tiers.Codex)
	if len(list) != 21+1+1+1 {
		t.Fatalf("%d ops", len(list))
	}
	if list[0].Label != "ladder-read-fast (session model, low)" {
		t.Errorf("label = %q", list[0].Label)
	}
	if list[0].Path != filepath.Join(home, ".codex", "agents", "ladder-read-fast.toml") {
		t.Errorf("path = %s", list[0].Path)
	}
	byName := map[string]string{}
	for _, op := range list {
		byName[filepath.Base(op.Path)] = op.Content
	}
	research := byName["ladder-researcher-fast.toml"]
	for _, want := range []string{
		`name = "ladder-researcher-fast"`,
		`model_reasoning_effort = "low"`,
		`sandbox_mode = "read-only"`,
		`web_search = "live"`,
		"developer_instructions = \"\"\"\n",
	} {
		if !strings.Contains(research, want) {
			t.Errorf("researcher toml lacks %s", want)
		}
	}
	if strings.Contains(research, "\nmodel = ") {
		t.Error("codex agent sets a model")
	}
	edit := byName["ladder-edit-balanced.toml"]
	if !strings.Contains(edit, `sandbox_mode = "workspace-write"`) || strings.Contains(edit, "web_search") {
		t.Errorf("edit toml = %s", edit[:200])
	}
	if !strings.HasSuffix(byName["ladder-orchestrator.toml"], "\"\"\"\n") || !strings.Contains(byName["ladder-orchestrator.toml"], `sandbox_mode = "workspace-write"`) {
		t.Error("orchestrator toml")
	}
	if !strings.Contains(byName["ladder-orchestrator.toml"], "session model, high effort") {
		t.Error("orchestrator body lacks the codex model names")
	}
}

func TestClaudeAndPiAgentFrontmatter(t *testing.T) {
	ctx, _ := ctxFor(t, nil)
	files := func(rt tiers.Runtime) map[string]string {
		out := map[string]string{}
		for _, op := range byComponent(opsFor(ctx, rt), "agents") {
			out[filepath.Base(op.Path)] = op.Content
		}
		return out
	}
	claude := files(tiers.Claude)
	if !strings.Contains(claude["ladder-edit-fast.md"], "\ntools: Read, Edit, Write, Grep, Glob, Bash\n---\n\n") {
		t.Errorf("claude edit = %.300s", claude["ladder-edit-fast.md"])
	}
	design := claude["ladder-designer-deep.md"]
	if !strings.Contains(design, "\ndisallowedTools: Bash, Edit, Write, NotebookEdit\n") || strings.Contains(design, "\ntools:") {
		t.Errorf("claude designer = %.400s", design)
	}
	if strings.Contains(claude["ladder-orchestrator.md"], "tools:") || !strings.Contains(claude["ladder-orchestrator.md"], "\nmodel: claude-opus-5-5\n") {
		t.Errorf("claude orchestrator = %.300s", claude["ladder-orchestrator.md"])
	}
	pi := files(tiers.Pi)
	if !strings.Contains(pi["ladder-reviewer-deep.md"], "\nthinking: high\ntools:\n  - read\n  - grep\n  - find\n  - ls\n  - bash\n---\n\n") {
		t.Errorf("pi reviewer = %.400s", pi["ladder-reviewer-deep.md"])
	}
	if !strings.Contains(pi["ladder-orchestrator.md"], "\nthinking: high\n---\n\n") {
		t.Errorf("pi orchestrator = %.300s", pi["ladder-orchestrator.md"])
	}
}

func TestOpencodePermissions(t *testing.T) {
	ctx, _ := ctxFor(t, nil)
	files := map[string]string{}
	for _, op := range byComponent(opsFor(ctx, tiers.OpenCode), "agents") {
		files[filepath.Base(op.Path)] = op.Content
	}
	if !strings.Contains(files["ladder-read-fast.md"], "mode: subagent\nmodel: anthropic/claude-haiku-5-5\npermission:\n  edit: deny\n  bash: deny\n  task: deny\n---\n") {
		t.Errorf("read = %.300s", files["ladder-read-fast.md"])
	}
	if !strings.Contains(files["ladder-edit-fast.md"], "permission:\n  task: deny\n---\n") {
		t.Errorf("edit = %.300s", files["ladder-edit-fast.md"])
	}
	review := files["ladder-reviewer-fast.md"]
	want := "  edit: deny\n  bash:\n    \"*\": deny\n    \"git diff\": allow\n    \"git diff *\": allow\n" +
		"    \"git log\": allow\n    \"git log *\": allow\n    \"git show\": allow\n    \"git show *\": allow\n" +
		"    \"git status\": allow\n    \"git status *\": allow\n  task: deny\n---\n"
	if !strings.Contains(review, want) {
		t.Errorf("review = %.600s", review)
	}
	if strings.Contains(files["ladder-orchestrator.md"], "permission:") {
		t.Error("orchestrator limits permissions")
	}
}

func TestReadOnlyRole(t *testing.T) {
	for _, r := range tiers.Roles {
		if got := runtimes.ReadOnlyRole(r); got != (r != tiers.RoleEdit) {
			t.Errorf("ReadOnlyRole(%s) = %v", r, got)
		}
	}
	for _, r := range tiers.Roles {
		if len(runtimes.ClaudeTools[r]) == 0 || len(runtimes.PiTools[r]) == 0 {
			t.Errorf("role %s has no tools", r)
		}
	}
	if len(runtimes.ClaudeMCPRoles) != 2 || len(runtimes.ClaudeFigmaServers) != 3 || len(runtimes.ReviewGitCommands) != 4 {
		t.Error("tool tables changed")
	}
}

func TestOpencodeConfigPath(t *testing.T) {
	dir := t.TempDir()
	if got := runtimes.OpencodeConfigPath(dir); got != filepath.Join(dir, "opencode.json") {
		t.Errorf("empty dir: %s", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runtimes.OpencodeConfigPath(dir); got != filepath.Join(dir, "opencode.jsonc") {
		t.Errorf("with jsonc: %s", got)
	}
}

func TestOpencodeReviewOps(t *testing.T) {
	ctx, home := ctxFor(t, nil)
	dir := filepath.Join(home, ".config", "opencode")
	review := byComponent(opsFor(ctx, tiers.OpenCode), "review-models")
	if len(review) != 5 {
		t.Fatalf("review ops = %v", labels(review))
	}
	op := review[2]
	if op.Kind != manifest.KindJSONSet || op.Path != filepath.Join(dir, "opencode.json") || !op.RequireParent ||
		!slices.Equal(op.Pointer, []string{"agent", "review-readability", "model"}) ||
		op.Value.Str != "anthropic/claude-haiku-5-5" || op.Label != "review-readability → fast (anthropic/claude-haiku-5-5)" {
		t.Errorf("op = %+v", op)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.jsonc"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, op := range byComponent(opsFor(ctx, tiers.OpenCode), "review-models") {
		if op.Path != filepath.Join(dir, "opencode.jsonc") {
			t.Errorf("path = %s", op.Path)
		}
	}
}

func TestReviewModelsWithoutAModel(t *testing.T) {
	ctx, _ := ctxFor(t, func(c *config.Config) {
		for _, rt := range []tiers.Runtime{tiers.Claude, tiers.OpenCode, tiers.Pi} {
			c.Tiers[rt] = tiers.TierMap{
				tiers.Fast:     {Effort: tiers.EffortLow},
				tiers.Balanced: {Effort: tiers.EffortMedium},
				tiers.Deep:     {Effort: tiers.EffortHigh},
			}
		}
	})
	for _, rt := range []tiers.Runtime{tiers.Claude, tiers.OpenCode} {
		if got := byComponent(opsFor(ctx, rt), "review-models"); len(got) != 0 {
			t.Errorf("%s review ops = %v", rt, labels(got))
		}
	}
	pi := byComponent(opsFor(ctx, tiers.Pi), "review-models")
	if len(pi) != 5*3 {
		t.Fatalf("pi review ops = %v", labels(pi))
	}
	if pi[0].Label != "review-risk thinking → medium" {
		t.Errorf("label = %q", pi[0].Label)
	}
	agents := byComponent(opsFor(ctx, tiers.Claude), "agents")
	if strings.Contains(agents[0].Content, "\nmodel:") || agents[0].Label != "ladder-read-fast (session model, low)" {
		t.Errorf("agent = %.200s / %q", agents[0].Content, agents[0].Label)
	}
}

func TestPiReviewOps(t *testing.T) {
	ctx, home := ctxFor(t, nil)
	review := byComponent(opsFor(ctx, tiers.Pi), "review-models")
	if len(review) != 5*6 {
		t.Fatalf("%d ops", len(review))
	}
	pi := filepath.Join(home, ".pi", "agent")
	models := filepath.Join(home, ".pi", "gentle-ai", "models.json")
	profiles := filepath.Join(pi, "subagents.json")
	type want struct {
		kind          manifest.Kind
		path          string
		pointer       []string
		key, value    string
		label         string
		requireParent bool
	}
	wants := []want{
		{manifest.KindFrontmatter, filepath.Join(pi, "agents", "review-risk.md"), nil, "model", "anthropic/claude-sonnet-5-5", "review-risk → balanced (anthropic/claude-sonnet-5-5)", false},
		{manifest.KindJSONSet, models, []string{"review-risk", "model"}, "", "anthropic/claude-sonnet-5-5", "review-risk → balanced (anthropic/claude-sonnet-5-5) [models.json]", true},
		{manifest.KindJSONSet, profiles, []string{"model_profiles", "review-risk", "model"}, "", "anthropic/claude-sonnet-5-5", "review-risk → balanced (anthropic/claude-sonnet-5-5) [subagents.json]", true},
		{manifest.KindFrontmatter, filepath.Join(pi, "agents", "review-risk.md"), nil, "thinking", "medium", "review-risk thinking → medium", false},
		{manifest.KindJSONSet, models, []string{"review-risk", "thinking"}, "", "medium", "review-risk thinking → medium [models.json]", true},
		{manifest.KindJSONSet, profiles, []string{"model_profiles", "review-risk", "effort"}, "", "medium", "review-risk effort → medium [subagents.json]", true},
	}
	for i, w := range wants {
		op := review[i]
		value := op.FrontmatterValue
		if op.Value != nil {
			value = op.Value.Str
		}
		if op.Kind != w.kind || op.Path != w.path || op.Key != w.key || value != w.value || op.Label != w.label ||
			op.RequireParent != w.requireParent || !slices.Equal(op.Pointer, w.pointer) || op.Runtime != tiers.Pi || op.Component != "review-models" {
			t.Errorf("op %d = %+v", i, op)
		}
	}
}

func TestSkillAndInstructionsPaths(t *testing.T) {
	ctx, home := ctxFor(t, nil)
	want := map[tiers.Runtime][2]string{
		tiers.Claude:   {filepath.Join(home, ".claude", "skills"), filepath.Join(home, ".claude", "CLAUDE.md")},
		tiers.OpenCode: {filepath.Join(home, ".config", "opencode", "skills"), filepath.Join(home, ".config", "opencode", "AGENTS.md")},
		tiers.Codex:    {filepath.Join(home, ".codex", "skills"), filepath.Join(home, ".codex", "AGENTS.md")},
		tiers.Pi:       {filepath.Join(home, ".pi", "agent", "skills"), filepath.Join(home, ".pi", "agent", "AGENTS.md")},
	}
	for rt, w := range want {
		list := opsFor(ctx, rt)
		skill, block := byComponent(list, "skill")[0], byComponent(list, "instructions")[0]
		if skill.Path != filepath.Join(w[0], "model-ladder", "SKILL.md") || block.Path != w[1] {
			t.Errorf("%s: skill %s, instructions %s", rt, skill.Path, block.Path)
		}
		if block.Kind != manifest.KindBlock || skill.Kind != manifest.KindFile || block.Label != "instructions block" || skill.Label != "skill model-ladder" {
			t.Errorf("%s: kinds/labels %+v %+v", rt, skill, block)
		}
	}
}
