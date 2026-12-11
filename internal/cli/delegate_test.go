package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// Ports of tests/delegate.test.ts. The fake runtimes are one Go program, built once per test
// binary into the first caller's temp folder and kept in memory, then written as claude,
// codex, opencode and pi into each test's own folder, so no build output outlives the tests.
var (
	fakeOnce sync.Once
	fakeData []byte
	fakeErr  error
)

func builtFakeRuntime(t testing.TB) []byte {
	t.Helper()
	fakeOnce.Do(func() {
		bin := filepath.Join(t.TempDir(), "fakeruntime"+exeSuffix())
		out, err := exec.Command("go", "build", "-o", bin, "../delegate/testdata/fakeruntime").CombinedOutput()
		if err != nil {
			fakeErr = fmt.Errorf("%w\n%s", err, out)
			return
		}
		fakeData, fakeErr = os.ReadFile(bin)
	})
	if fakeErr != nil {
		t.Fatalf("build fakeruntime: %v", fakeErr)
	}
	return fakeData
}

// exeSuffix is the extension Windows needs to run the fake runtimes; exec.LookPath finds
// claude.exe through PATHEXT.
func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

type fakeCall struct {
	Bin       string   `json:"bin"`
	Args      []string `json:"args"`
	Stdin     string   `json:"stdin"`
	Delegated string   `json:"delegated"`
}

type delegateEnv struct {
	t    *testing.T
	home string
	log  string
}

// newDelegateEnv isolates HOME, puts the fake runtimes first on PATH and installs the agents.
func newDelegateEnv(t *testing.T) *delegateEnv {
	t.Helper()
	data := builtFakeRuntime(t)
	origPath := paths.FromOS().Var("PATH")
	home := contentEnv(t)
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "codex", "opencode", "pi"} {
		if err := os.WriteFile(filepath.Join(bin, name+exeSuffix()), data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e := &delegateEnv{t: t, home: home, log: filepath.Join(home, "calls.jsonl")}
	e.setPath(bin + string(os.PathListSeparator) + origPath)
	t.Setenv("FAKE_LOG", e.log)
	t.Setenv("FAKE_PLAN", "")
	t.Setenv("NO_COLOR", "1")
	for _, name := range []string{"AGENT_CONFIG_DELEGATED", "MODEL_LADDER_DELEGATED", "AGENT_CONFIG_RUNTIME", "CLAUDECODE"} {
		t.Setenv(name, "")
	}
	// Claude and OpenCode pick ladder agents by name, so install their agent files.
	code, _, errs := e.run("", "install", "--runtime", "claude", "--runtime", "opencode", "--component", "agents", "--yes")
	if code != ExitOK {
		t.Fatalf("install: code %d: %s", code, errs)
	}
	return e
}

func (e *delegateEnv) setPath(p string) { e.t.Setenv("PATH", p) }

func (e *delegateEnv) run(stdin string, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := executeWith(args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func (e *delegateEnv) calls() []fakeCall {
	b, err := os.ReadFile(e.log)
	if err != nil {
		return nil
	}
	var out []fakeCall
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var c fakeCall
		if err := json.Unmarshal([]byte(l), &c); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

type delegateJSON struct {
	Runtime  string `json:"runtime"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	Reply    string `json:"reply"`
	Attempts []struct {
		Tier   string `json:"tier"`
		Model  string `json:"model"`
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"attempts"`
}

func parseDelegateJSON(t *testing.T, out string) delegateJSON {
	t.Helper()
	var d delegateJSON
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("stdout is not JSON: %v: %q", err, out)
	}
	return d
}

func hasAll(t *testing.T, what string, args []string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(args, w) {
			t.Errorf("%s: %q missing from %q", what, w, args)
		}
	}
}

func hasNone(t *testing.T, what string, args []string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if slices.Contains(args, w) {
			t.Errorf("%s: %q present in %q", what, w, args)
		}
	}
}

func anyPrefix(args []string, prefix string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, prefix) })
}

func last(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[len(args)-1]
}

func need(t *testing.T, calls []fakeCall, n int) bool {
	t.Helper()
	if len(calls) < n {
		t.Fatalf("got %d runtime calls, want at least %d", len(calls), n)
		return false
	}
	return true
}

func TestDelegateClimbs(t *testing.T) {
	e := newDelegateEnv(t)
	t.Setenv("FAKE_PLAN", "claude-haiku-5-5=escalate")
	code, out, errs := e.run("", "delegate", "read", "--runtime", "claude", "Where is X?")
	if code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	if got, want := strings.TrimSpace(out), "STATUS: done\nANSWER:\n- answered by claude-sonnet-5-5"; got != want {
		t.Errorf("stdout = %q", got)
	}
	for _, w := range []string{
		"read fast (claude-haiku-5-5) running…",
		"read fast (claude-haiku-5-5) → escalate",
		"read balanced (claude-sonnet-5-5) → done",
	} {
		if !strings.Contains(errs, w) {
			t.Errorf("stderr lacks %q: %q", w, errs)
		}
	}
	calls := e.calls()
	need(t, calls, 2)
	hasAll(t, "first", calls[0].Args, "-p", "--agent", "ladder-read-fast", "--allowedTools", "Read", "Grep", "Glob")
	if a := calls[0].Args; len(a) < 2 || a[len(a)-2] != "--" || a[len(a)-1] != "Where is X?" {
		t.Errorf("first tail = %q", a)
	}
	if !strings.Contains(last(calls[1].Args), "Previous attempt (fast rung, STATUS: escalate)") {
		t.Errorf("second prompt = %q", last(calls[1].Args))
	}
}

func TestDelegateClaudeEditShell(t *testing.T) {
	e := newDelegateEnv(t)
	e.run("", "delegate", "edit", "--runtime", "claude", "write it")
	e.run("", "delegate", "edit", "--runtime", "claude", "--verify", "npm test", "write it")
	calls := e.calls()
	need(t, calls, 2)
	plain, verified := calls[0], calls[1]
	if plain.Delegated != "1" {
		t.Errorf("delegated = %q", plain.Delegated)
	}
	hasAll(t, "plain", plain.Args, "--agent", "ladder-edit-fast", "--permission-mode", "acceptEdits")
	if anyPrefix(plain.Args, "Bash") {
		t.Errorf("plain edit has a shell: %q", plain.Args)
	}
	hasAll(t, "verified", verified.Args, "Bash(npm test)")
	if !strings.Contains(last(verified.Args), "Verify command (the only shell command you may run): npm test") {
		t.Errorf("verified prompt = %q", last(verified.Args))
	}
}

func TestDelegateRefusesNested(t *testing.T) {
	e := newDelegateEnv(t)
	for _, marker := range []string{"AGENT_CONFIG_DELEGATED", "MODEL_LADDER_DELEGATED"} {
		t.Setenv(marker, "1")
		code, _, errs := e.run("", "delegate", "read", "--runtime", "claude", "x")
		if code != 4 || !strings.Contains(errs, "no nested delegation") {
			t.Errorf("%s: code %d stderr %q", marker, code, errs)
		}
		t.Setenv(marker, "")
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d runtime calls", n)
	}
}

func TestDelegateNoClimb(t *testing.T) {
	e := newDelegateEnv(t)
	t.Setenv("FAKE_PLAN", "claude-haiku-5-5=partial")
	code, out, _ := e.run("", "delegate", "read", "--runtime", "claude", "--no-climb", "--json", "q")
	if code != 3 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	if d.Status != "partial" || len(d.Attempts) != 1 {
		t.Errorf("json = %+v", d)
	}
}

func TestDelegateCrashClimbs(t *testing.T) {
	e := newDelegateEnv(t)
	t.Setenv("FAKE_PLAN", "claude-haiku-5-5=crash,claude-sonnet-5-5=crash,claude-opus-5-5=crash")
	code, out, _ := e.run("", "delegate", "read", "--runtime", "claude", "--json", "q")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	var tierNames []string
	for _, a := range d.Attempts {
		tierNames = append(tierNames, a.Tier)
	}
	if !slices.Equal(tierNames, []string{"fast", "balanced", "deep"}) {
		t.Errorf("tiers = %q", tierNames)
	}
	if d.Attempts[0].Error != "claude exited with 7: boom" {
		t.Errorf("error = %q", d.Attempts[0].Error)
	}
}

func TestDelegateTimeout(t *testing.T) {
	e := newDelegateEnv(t)
	t.Setenv("FAKE_PLAN", "claude-haiku-5-5=sleep")
	code, out, _ := e.run("", "delegate", "read", "--runtime", "claude", "--timeout", "1", "--max-time", "1", "--json", "q")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	if len(d.Attempts) != 1 || d.Attempts[0].Error != "timed out after 1s" {
		t.Errorf("attempts = %+v", d.Attempts)
	}
}

func TestDelegateCodex(t *testing.T) {
	e := newDelegateEnv(t)
	code, out, errs := e.run("Summarize the logs", "delegate", "read", "--runtime", "codex", "--tier", "deep", "-")
	if code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	if !strings.Contains(out, "answered by default") {
		t.Errorf("stdout = %q", out)
	}
	calls := e.calls()
	need(t, calls, 1)
	hasAll(t, "codex", calls[0].Args, "exec", "-s", "read-only", "-c", `model_reasoning_effort="high"`)
	if !strings.Contains(calls[0].Stdin, "You are a read-only worker on the model ladder") || !strings.Contains(calls[0].Stdin, "Summarize the logs") {
		t.Errorf("stdin = %q", calls[0].Stdin)
	}
}

func TestDelegateOpenCodeLeadingDash(t *testing.T) {
	e := newDelegateEnv(t)
	code, _, errs := e.run("", "delegate", "read", "--runtime", "opencode", "--", "- list the callers")
	if code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	calls := e.calls()
	need(t, calls, 1)
	want := []string{"run", "--agent", "ladder-read-fast", "--model", "anthropic/claude-haiku-5-5"}
	if a := calls[0].Args; len(a) < 5 || !slices.Equal(a[:5], want) {
		t.Errorf("args = %q", a)
	}
	if last(calls[0].Args) != "Task:\n- list the callers" {
		t.Errorf("task = %q", last(calls[0].Args))
	}
}

func TestDelegateOpenCodeRefusesEditingReader(t *testing.T) {
	e := newDelegateEnv(t)
	agent := filepath.Join(e.home, ".config/opencode/agents/ladder-read-fast.md")
	b, err := os.ReadFile(agent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte(strings.Replace(string(b), "  edit: deny\n", "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := e.run("", "delegate", "read", "--runtime", "opencode", "--json", "q")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	if len(d.Attempts) != 1 || !strings.Contains(d.Attempts[0].Error, "no longer denies edit and bash") {
		t.Errorf("attempts = %+v", d.Attempts)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d runtime calls", n)
	}
}

func TestDelegatePiTools(t *testing.T) {
	e := newDelegateEnv(t)
	e.run("", "delegate", "read", "--runtime", "pi", "q")
	e.run("", "delegate", "edit", "--runtime", "pi", "q")
	e.run("", "delegate", "edit", "--runtime", "pi", "--verify", "make test", "q")
	calls := e.calls()
	need(t, calls, 3)
	hasAll(t, "read", calls[0].Args, "-p", "--no-session", "--tools", "read,grep,find,ls", "--thinking", "low", "--append-system-prompt")
	hasAll(t, "edit", calls[1].Args, "--tools", "read,grep,find,ls,edit,write")
	hasAll(t, "verified", calls[2].Args, "--tools", "read,grep,find,ls,edit,write,bash")
}

func TestDelegateReadOnlyRoles(t *testing.T) {
	e := newDelegateEnv(t)
	if code, _, errs := e.run("", "delegate", "explore", "--runtime", "claude", "map it"); code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	e.run("", "delegate", "research", "--runtime", "claude", "find it")
	e.run("", "delegate", "review", "--runtime", "claude", "--tier", "deep", "review it")
	e.run("", "delegate", "research", "--runtime", "codex", "find it")
	e.run("", "delegate", "review", "--runtime", "codex", "review it")
	e.run("", "delegate", "explore", "--runtime", "pi", "map it")
	e.run("", "delegate", "review", "--runtime", "pi", "review it")
	calls := e.calls()
	need(t, calls, 7)
	explore, research, review := calls[0], calls[1], calls[2]
	codexResearch, codexReview, piExplore, piReview := calls[3], calls[4], calls[5], calls[6]
	hasAll(t, "explore", explore.Args, "--agent", "ladder-explorer-fast")
	if anyPrefix(explore.Args, "Bash") || slices.Contains(explore.Args, "Edit") {
		t.Errorf("explore args = %q", explore.Args)
	}
	hasAll(t, "research", research.Args, "--agent", "ladder-researcher-fast", "WebSearch", "WebFetch")
	hasAll(t, "review", review.Args, "--agent", "ladder-reviewer-deep", "Bash(git diff:*)")
	hasNone(t, "review", review.Args, "Bash", "--permission-mode")
	if a := codexResearch.Args; len(a) < 2 || a[0] != "--search" || a[1] != "exec" {
		t.Errorf("codex research args = %q", a)
	}
	hasAll(t, "codex research", codexResearch.Args, "-s", "read-only")
	if !strings.Contains(codexResearch.Stdin, "You are a researcher on the model ladder") {
		t.Errorf("codex research stdin = %q", codexResearch.Stdin)
	}
	hasAll(t, "codex review", codexReview.Args, "-s", "read-only")
	hasNone(t, "codex review", codexReview.Args, "--search")
	hasAll(t, "pi explore", piExplore.Args, "--tools", "read,grep,find,ls")
	hasAll(t, "pi review", piReview.Args, "--tools", "read,grep,find,ls,bash")
}

func TestDelegateDesignAndUX(t *testing.T) {
	e := newDelegateEnv(t)
	if code, _, errs := e.run("", "delegate", "design", "--runtime", "claude", "--tier", "balanced", "rules"); code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	e.run("", "delegate", "ux", "--runtime", "codex", "flow")
	e.run("", "delegate", "ux", "--runtime", "pi", "flow")
	calls := e.calls()
	need(t, calls, 3)
	design, codexUx, piUx := calls[0], calls[1], calls[2]
	hasAll(t, "design", design.Args, "--agent", "ladder-designer-balanced")
	if anyPrefix(design.Args, "Bash") || slices.Contains(design.Args, "Edit") || slices.Contains(design.Args, "Write") {
		t.Errorf("design args = %q", design.Args)
	}
	hasNone(t, "design", design.Args, "--permission-mode")
	// Headless runs deny tools that are not allowed up front, so the Figma servers are listed.
	hasAll(t, "design", design.Args, "mcp__plugin_figma_figma", "mcp__figma", "mcp__claude_ai_Figma")
	hasAll(t, "codex ux", codexUx.Args, "-s", "read-only")
	if !strings.Contains(codexUx.Stdin, "You are a user-experience analyst on the model ladder") {
		t.Errorf("codex ux stdin = %q", codexUx.Stdin)
	}
	hasAll(t, "pi ux", piUx.Args, "--tools", "read,grep,find,ls")
}

func TestDelegateOpenCodeRefusesOpenReviewer(t *testing.T) {
	e := newDelegateEnv(t)
	agent := filepath.Join(e.home, ".config/opencode/agents/ladder-reviewer-fast.md")
	b, err := os.ReadFile(agent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte(strings.Replace(string(b), "    \"*\": deny\n", "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, _ := e.run("", "delegate", "review", "--runtime", "opencode", "--no-climb", "--json", "q")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	if len(d.Attempts) == 0 || !strings.Contains(d.Attempts[0].Error, "no longer denies edit and bash") {
		t.Errorf("attempts = %+v", d.Attempts)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d runtime calls", n)
	}
}

func TestDelegateEditTellsNextRungAboutChangedFiles(t *testing.T) {
	e := newDelegateEnv(t)
	work := filepath.Join(e.home, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@e", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@e",
	} {
		t.Setenv(k, v)
	}
	git := func(a ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", work}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", a, err, out)
		}
	}
	git("init", "-q")
	file := filepath.Join(work, "retry.ts")
	if err := os.WriteFile(file, []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-q", "-m", "base")
	if err := os.WriteFile(file, []byte("a\nhalf done\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PLAN", "claude-haiku-5-5=partial")
	e.run("", "delegate", "edit", "--runtime", "claude", "--cwd", work, "fix retry")
	calls := e.calls()
	need(t, calls, 2)
	second := last(calls[1].Args)
	if !strings.Contains(second, "already changed these files") || !strings.Contains(second, "retry.ts") {
		t.Errorf("second prompt = %q", second)
	}
}

func TestDelegateMissingRuntimeOrAgentFailsOnce(t *testing.T) {
	e := newDelegateEnv(t)
	// A PATH with git but no pi, whatever the machine has in /usr/bin.
	noPi := t.TempDir()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitPath, filepath.Join(noPi, "git")); err != nil {
		t.Fatal(err)
	}
	e.setPath(noPi)
	code, out, _ := e.run("", "delegate", "read", "--runtime", "pi", "--json", "q")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	if len(d.Attempts) == 0 || !strings.Contains(d.Attempts[0].Error, "pi is not installed") {
		t.Errorf("attempts = %+v", d.Attempts)
	}

	if err := os.Remove(filepath.Join(e.home, ".claude/agents/ladder-read-fast.md")); err != nil {
		t.Fatal(err)
	}
	_, out, _ = e.run("", "delegate", "read", "--runtime", "claude", "--json", "q")
	missing := parseDelegateJSON(t, out)
	if len(missing.Attempts) != 1 || !strings.Contains(missing.Attempts[0].Error, "ladder-read-fast is not installed for claude") {
		t.Errorf("attempts = %+v", missing.Attempts)
	}
}

func TestDelegatePicksRuntime(t *testing.T) {
	e := newDelegateEnv(t)
	t.Setenv("AGENT_CONFIG_RUNTIME", "codex")
	t.Setenv("CLAUDECODE", "1")
	e.run("", "delegate", "read", "q")
	t.Setenv("AGENT_CONFIG_RUNTIME", "")
	e.run("", "delegate", "read", "q")
	t.Setenv("CLAUDECODE", "")
	e.run("", "delegate", "read", "q")
	var bins []string
	for _, c := range e.calls() {
		bins = append(bins, c.Bin)
	}
	// MODEL_LADDER_RUNTIME is no fallback in Go (documented in testdata/differences/cli.yaml).
	if want := []string{"codex", "claude", "claude"}; !slices.Equal(bins, want) {
		t.Errorf("bins = %q, want %q", bins, want)
	}
}

func TestDelegateUsageErrors(t *testing.T) {
	e := newDelegateEnv(t)
	for _, args := range [][]string{
		{"delegate", "write", "--runtime", "claude", "q"},
		{"delegate", "read", "--runtime", "claude", "--tier", "huge", "q"},
		{"delegate", "read", "--runtime", "claude", "-"},
		{"delegate", "read", "--runtime", "claude", "--verify", "x", "q"},
		{"delegate", "review", "--runtime", "claude", "--verify", "x", "q"},
	} {
		if code, _, _ := e.run("", args...); code != 2 {
			t.Errorf("%q: code = %d", args, code)
		}
	}
	for _, c := range []struct {
		want string
		args []string
	}{
		{"read, explore, research, design, ux, edit, review", []string{"delegate", "write", "--runtime", "claude", "q"}},
		{"is not a directory", []string{"delegate", "read", "--runtime", "claude", "--cwd", filepath.Join(e.home, "nope"), "q"}},
		{"--yes does not apply to delegate", []string{"delegate", "read", "--runtime", "claude", "--yes", "q"}},
		{"--tier only applies to delegate", []string{"install", "--tier", "deep", "--yes"}},
	} {
		if _, _, errs := e.run("", c.args...); !strings.Contains(errs, c.want) {
			t.Errorf("%q: stderr %q lacks %q", c.args, errs, c.want)
		}
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d runtime calls", n)
	}
}

func TestDelegateNeverReadsStdinUnlessAsked(t *testing.T) {
	e := newDelegateEnv(t)
	code, _, errs := e.run("this would be the task", "delegate", "read", "--runtime", "claude")
	if code != 2 || !strings.Contains(errs, `"-" to read stdin`) {
		t.Errorf("code %d stderr %q", code, errs)
	}
	if n := len(e.calls()); n != 0 {
		t.Errorf("%d runtime calls", n)
	}
}

func TestDelegateTimeoutSendsSIGTERM(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("SIGTERM is unix-only")
	}
	e := newDelegateEnv(t)
	termLog := filepath.Join(e.home, "term.log")
	t.Setenv("FAKE_TERM_LOG", termLog)
	t.Setenv("FAKE_PLAN", "claude-haiku-5-5=trap")
	code, out, _ := e.run("", "delegate", "read", "--runtime", "claude", "--timeout", "1", "--max-time", "1", "--json", "q")
	if code != 1 {
		t.Errorf("code = %d", code)
	}
	d := parseDelegateJSON(t, out)
	if len(d.Attempts) != 1 || d.Attempts[0].Error != "timed out after 1s" {
		t.Errorf("attempts = %+v", d.Attempts)
	}
	if b, _ := os.ReadFile(termLog); string(b) != "SIGTERM\n" {
		t.Errorf("term log = %q", b)
	}
}

func TestDelegateHugeMaxTime(t *testing.T) {
	e := newDelegateEnv(t)
	code, out, errs := e.run("", "delegate", "read", "--runtime", "claude", "--max-time", "1e300", "--json", "q")
	if code != 0 {
		t.Fatalf("code %d: %s", code, errs)
	}
	if d := parseDelegateJSON(t, out); len(d.Attempts) != 1 || d.Attempts[0].Status != "done" {
		t.Errorf("attempts = %+v", d.Attempts)
	}
}

func TestToFixed1Seconds(t *testing.T) {
	for ms, want := range map[int64]string{0: "0.0", 150: "0.1", 250: "0.3", 1234: "1.2", 2050: "2.0", 99950: "100.0"} {
		if got := toFixed1Seconds(ms); got != want {
			t.Errorf("toFixed1Seconds(%d) = %s, want %s", ms, got, want)
		}
	}
}
