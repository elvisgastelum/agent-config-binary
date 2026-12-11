package delegate

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func TestParseStatusAndSafePrompt(t *testing.T) {
	for in, want := range map[string]Status{
		"STATUS: done\nANSWER: x":             StatusDone,
		"  status: Escalate - needs judgment": StatusEscalate,
		"no status here":                      StatusPartial,
		"intro\nSTATUS: partial\nmore":        StatusPartial,
		"STATUS: donezo":                      StatusPartial,
	} {
		if got := ParseStatus(in); got != want {
			t.Errorf("ParseStatus(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SafePrompt("--model x"); got != "Task:\n--model x" {
		t.Errorf("SafePrompt dash = %q", got)
	}
	if got := SafePrompt("  \n-x"); got != "Task:\n  \n-x" {
		t.Errorf("SafePrompt spaced dash = %q", got)
	}
	if got := SafePrompt("Question: y"); got != "Question: y" {
		t.Errorf("SafePrompt plain = %q", got)
	}
}

func inv(rt tiers.Runtime, role tiers.Role, verify, prompt string) Invocation {
	req := Request{Role: role, Tier: tiers.Fast, Runtime: rt, Prompt: prompt, Cwd: "/work", Verify: verify}
	return BuildInvocation(req, tiers.Fast, tiers.DefaultTierMap(rt), prompt, "/scratch")
}

func after(args []string, flag string) []string {
	i := slices.Index(args, flag)
	if i < 0 {
		return nil
	}
	return args[i+1:]
}

func TestBuildInvocationClaude(t *testing.T) {
	read := inv(tiers.Claude, tiers.RoleRead, "", "q")
	if read.Bin != "claude" || !slices.Equal(read.Args[:6], []string{"-p", "--agent", "ladder-read-fast", "--output-format", "json", "--allowedTools"}) {
		t.Fatalf("read args = %v", read.Args)
	}
	if !slices.Equal(read.Args[6:], []string{"Read", "Grep", "Glob", "--model", "claude-haiku-5-5", "--", "q"}) {
		t.Errorf("read tail = %v", read.Args[6:])
	}
	edit := inv(tiers.Claude, tiers.RoleEdit, "", "q")
	if slices.Contains(edit.Args, "Bash") || !slices.Contains(edit.Args, "acceptEdits") || !slices.Contains(edit.Args, "Edit") {
		t.Errorf("edit args = %v", edit.Args)
	}
	ev := inv(tiers.Claude, tiers.RoleEdit, "go test ./...", "q")
	if !slices.Contains(ev.Args, "Bash(go test ./...)") || !strings.HasSuffix(ev.Args[len(ev.Args)-1], "Verify command (the only shell command you may run): go test ./...") {
		t.Errorf("edit+verify args = %v", ev.Args)
	}
	review := inv(tiers.Claude, tiers.RoleReview, "x", "q")
	for _, c := range []string{"Bash(git diff:*)", "Bash(git log:*)", "Bash(git show:*)", "Bash(git status:*)"} {
		if !slices.Contains(review.Args, c) {
			t.Errorf("review missing %s: %v", c, review.Args)
		}
	}
	if slices.Contains(review.Args, "--permission-mode") || strings.Contains(review.Args[len(review.Args)-1], "Verify") {
		t.Errorf("review args = %v", review.Args)
	}
	research := inv(tiers.Claude, tiers.RoleResearch, "", "q")
	if !slices.Contains(research.Args, "WebSearch") || slices.Contains(research.Args, "mcp__figma") {
		t.Errorf("research args = %v", research.Args)
	}
	design := inv(tiers.Claude, tiers.RoleDesign, "", "q")
	for _, s := range []string{"mcp__plugin_figma_figma", "mcp__figma", "mcp__claude_ai_Figma"} {
		if !slices.Contains(design.Args, s) {
			t.Errorf("design missing %s", s)
		}
	}
	for _, s := range []string{"Bash", "Edit", "Write", "--permission-mode"} {
		if slices.Contains(design.Args, s) {
			t.Errorf("design has %s", s)
		}
	}
	dash := inv(tiers.Claude, tiers.RoleRead, "", "-x")
	if dash.Args[len(dash.Args)-1] != "Task:\n-x" || dash.Args[len(dash.Args)-2] != "--" {
		t.Errorf("dash args = %v", dash.Args)
	}
}

func TestBuildInvocationCodex(t *testing.T) {
	research := inv(tiers.Codex, tiers.RoleResearch, "", "q")
	if research.Bin != "codex" || research.Args[0] != "--search" || research.Args[1] != "exec" {
		t.Errorf("research args = %v", research.Args)
	}
	if got := after(research.Args, "-s")[0]; got != "read-only" {
		t.Errorf("sandbox = %s", got)
	}
	if got := after(research.Args, "-c")[0]; got != `model_reasoning_effort="low"` {
		t.Errorf("effort = %s", got)
	}
	if research.OutFile != filepath.FromSlash("/scratch/last-message.txt") || research.Args[len(research.Args)-1] != "-" || slices.Contains(research.Args, "-m") {
		t.Errorf("research = %+v", research)
	}
	if !strings.HasSuffix(research.Stdin, "\n\nq") {
		t.Errorf("stdin = %q", research.Stdin)
	}
	edit := inv(tiers.Codex, tiers.RoleEdit, "", "q")
	if edit.Args[0] != "exec" || after(edit.Args, "-s")[0] != "workspace-write" || after(edit.Args, "-C")[0] != "/work" {
		t.Errorf("edit args = %v", edit.Args)
	}
}

func TestBuildInvocationOpenCode(t *testing.T) {
	got := inv(tiers.OpenCode, tiers.RoleRead, "", "--flag")
	want := []string{"run", "--agent", "ladder-read-fast", "--model", "anthropic/claude-haiku-5-5", "Task:\n--flag"}
	if got.Bin != "opencode" || !slices.Equal(got.Args, want) {
		t.Errorf("args = %v", got.Args)
	}
}

func TestBuildInvocationPi(t *testing.T) {
	tools := func(i Invocation) string { return after(i.Args, "--tools")[0] }
	if got := tools(inv(tiers.Pi, tiers.RoleRead, "", "q")); got != "read,grep,find,ls" {
		t.Errorf("read tools = %s", got)
	}
	if got := tools(inv(tiers.Pi, tiers.RoleExplore, "", "q")); got != "read,grep,find,ls" {
		t.Errorf("explore tools = %s", got)
	}
	if got := tools(inv(tiers.Pi, tiers.RoleEdit, "", "q")); got != "read,grep,find,ls,edit,write" {
		t.Errorf("edit tools = %s", got)
	}
	ev := inv(tiers.Pi, tiers.RoleEdit, "make", "q")
	if tools(ev) != "read,grep,find,ls,edit,write,bash" {
		t.Errorf("edit+verify tools = %s", tools(ev))
	}
	if got := tools(inv(tiers.Pi, tiers.RoleReview, "", "q")); got != "read,grep,find,ls,bash" {
		t.Errorf("review tools = %s", got)
	}
	if ev.Bin != "pi" || after(ev.Args, "--thinking")[0] != "low" || after(ev.Args, "--model")[0] != "anthropic/claude-haiku-5-5" {
		t.Errorf("args = %v", ev.Args)
	}
	if !strings.HasSuffix(ev.Args[len(ev.Args)-1], "Verify command (the only shell command you may run): make") {
		t.Errorf("task = %q", ev.Args[len(ev.Args)-1])
	}
}

func TestAgentFileProblem(t *testing.T) {
	dir := t.TempDir()
	p := paths.New(map[string]string{"HOME": dir, "XDG_CONFIG_HOME": filepath.Join(dir, "cfg"), "CLAUDE_CONFIG_DIR": filepath.Join(dir, "claude")}, paths.Posix(), nil)
	want := "ladder-read-fast is not installed for claude; run `agent-config install model-ladder --runtime claude`"
	if got := AgentFileProblem(p, tiers.Claude, tiers.RoleRead, tiers.Fast); got != want {
		t.Errorf("claude missing = %q", got)
	}
	if got := AgentFileProblem(p, tiers.Codex, tiers.RoleRead, tiers.Fast); got != "" {
		t.Errorf("codex = %q", got)
	}
	agents := filepath.Join(dir, "cfg", "opencode", "agents")
	if err := os.MkdirAll(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(agents, "ladder-read-fast.md")
	write := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("---\npermission:\n  task: deny\n---\n")
	if got := AgentFileProblem(p, tiers.OpenCode, tiers.RoleRead, tiers.Fast); !strings.Contains(got, "no longer denies edit and bash (changed since install)") {
		t.Errorf("tampered = %q", got)
	}
	write("---\npermission:\n  edit: deny\n  bash: deny\n  task: deny\n---\n")
	if got := AgentFileProblem(p, tiers.OpenCode, tiers.RoleRead, tiers.Fast); got != "" {
		t.Errorf("intact = %q", got)
	}
}

func TestExtractReply(t *testing.T) {
	cases := []struct {
		name, stdout, reply, err string
	}{
		{"plain", "{\"result\":\"  hi \"}", "hi", ""},
		{"not json", "  raw text \n", "raw text", ""},
		{"null", " null ", "null", ""},
		{"string", `"x"`, "", ""},
		{"number", `5`, "", ""},
		{"error subtype", `{"is_error":true,"result":"bad","subtype":"max_turns"}`, "bad", "max_turns"},
		{"error default", `{"is_error":true}`, "", "agent error"},
		{"error non-string subtype", `{"is_error":1,"subtype":{"a":1}}`, "", `{"a":1}`},
		{"no result", `{"is_error":false}`, "", ""},
		{"null result", `{"result":null}`, "", ""},
		{"number result", `{"result":5}`, `{"result":5}`, ""},
	}
	for _, c := range cases {
		reply, errMsg := extractReply(tiers.Claude, c.stdout)
		if reply != c.reply || errMsg != c.err {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, reply, errMsg, c.reply, c.err)
		}
	}
	if reply, _ := extractReply(tiers.Codex, "  x\n"); reply != "x" {
		t.Errorf("codex reply = %q", reply)
	}
}

func TestUTF16Prefix(t *testing.T) {
	if got := utf16Prefix("abc", 2); got != "ab" {
		t.Errorf("got %q", got)
	}
	if got := utf16Prefix("a😀", 2); got != "a" {
		t.Errorf("split pair = %q", got)
	}
	if got := utf16Prefix("a😀", 3); got != "a😀" {
		t.Errorf("whole = %q", got)
	}
}
