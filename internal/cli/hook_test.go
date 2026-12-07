package cli

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

// guardEnvVars are the variables read-guard reads; the in-process replay sets each to its
// recorded value or "" (unset), so the developer's own settings cannot leak in.
var guardEnvVars = []string{
	"AGENT_CONFIG_GUARD", "AGENT_CONFIG_MIN_LINES", "MODEL_LADDER_GUARD", "MODEL_LADDER_MIN_LINES",
}

func readGuardFixtures(t testing.TB) (string, []hookfixtures.Case) {
	t.Helper()
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, "read-guard")
	if err != nil {
		t.Fatal(err)
	}
	var cases []hookfixtures.Case
	for _, c := range suite.Cases {
		if c.Hook != nil {
			cases = append(cases, c)
		}
	}
	if len(cases) == 0 {
		t.Fatal("no read-guard hook runs recorded")
	}
	return dir, cases
}

// TestHookReplaysReadGuard runs every recorded read-guard hook run through `agi hook
// read-guard` in process (the cobra command) and checks stdout, stderr and the exit code, and
// that the run wrote nothing under HOME: no preflight, notice or config write.
func TestHookReplaysReadGuard(t *testing.T) {
	dir, cases := readGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			for _, k := range guardEnvVars {
				t.Setenv(k, hookfixtures.Expand(h.Env[k], sandbox))
			}
			// HOME is recorded only for the last spawn; elsewhere point it at the empty sandbox
			// home, so a stray config write would show (no recorded hook input uses ~ or $HOME).
			home := filepath.Join(sandbox, "home")
			if v, ok := h.Env["HOME"]; ok {
				home = hookfixtures.Expand(v, sandbox)
			}
			t.Setenv("HOME", home)
			for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR"} {
				t.Setenv(k, "")
			}
			t.Chdir(hookfixtures.Expand(h.Cwd, sandbox))
			withStdin(t, hookfixtures.Expand(h.Stdin, sandbox))
			code, out, errs := run("hook", "read-guard")
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out != want || errs != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errs, h.ExitCode, want, h.Stderr)
			}
			if entries, err := os.ReadDir(filepath.Join(sandbox, "home")); err != nil || len(entries) != 0 {
				t.Errorf("hook wrote under HOME: %v %v", entries, err)
			}
		})
	}
}

var (
	agiOnce sync.Once
	agiBin  string
	agiErr  error
	// agiDir holds the built binary; TestMain removes it.
	agiDir string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if agiDir != "" {
		_ = os.RemoveAll(agiDir)
	}
	os.Exit(code)
}

// builtAgi builds cmd/agi once per test binary and returns its path.
func builtAgi(t testing.TB) string {
	t.Helper()
	agiOnce.Do(func() {
		dir, err := os.MkdirTemp("", "agi-hook-test-")
		agiDir = dir
		if err != nil {
			agiErr = err
			return
		}
		agiBin = filepath.Join(dir, "agi")
		out, err := exec.Command("go", "build", "-o", agiBin, "../../cmd/agi").CombinedOutput()
		if err != nil {
			agiErr = fmt.Errorf("%w\n%s", err, out)
		}
	})
	if agiErr != nil {
		t.Fatalf("build agi: %v", agiErr)
	}
	return agiBin
}

// runAgiHook runs the built binary as Claude Code would: `agi hook <name>` with exactly env,
// in cwd, with stdin on its standard input.
func runAgiHook(t testing.TB, bin, name, stdin, cwd string, env []string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bin, "hook", name)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode(), out.String(), errb.String()
	} else if err != nil {
		t.Fatal(err)
	}
	return 0, out.String(), errb.String()
}

// TestHookBinaryReplaysReadGuard runs every recorded read-guard hook run through the built
// agi binary, with the recorded environment and working directory, and checks stdout,
// stderr and the process exit code.
func TestHookBinaryReplaysReadGuard(t *testing.T) {
	bin := builtAgi(t)
	dir, cases := readGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			code, out, errs := runAgiHook(t, bin, "read-guard", hookfixtures.Expand(h.Stdin, sandbox),
				hookfixtures.Expand(h.Cwd, sandbox), hookfixtures.ExpandEnv(h.Env, sandbox))
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out != want || errs != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errs, h.ExitCode, want, h.Stderr)
			}
		})
	}
}

// TestHookBinaryFailsClosed checks the process exit code and message for names this build
// does not run: unported guards and unknown names exit 2, which blocks a PreToolUse call.
func TestHookBinaryFailsClosed(t *testing.T) {
	bin := builtAgi(t)
	cwd := t.TempDir()
	for name, want := range map[string]string{
		"commit-guard":   "error: agi hook commit-guard is not implemented in this build\n",
		"brief-guard":    "error: agi hook brief-guard is not implemented in this build\n",
		"planning-guard": "error: agi hook planning-guard is not implemented in this build\n",
		"whatever":       "error: unknown hook \"whatever\" (known: brief-guard, commit-guard, planning-guard, read-guard)\n",
	} {
		code, out, errs := runAgiHook(t, bin, name, "{}", cwd, []string{"HOME=" + cwd})
		if code != 2 || out != "" || errs != want {
			t.Errorf("%s: code %d stdout %q stderr %q, want 2 and %q", name, code, out, errs, want)
		}
	}
}

// hookTimingRuns is how many timed runs TestHookMedianRunTime takes the median of.
const hookTimingRuns = 31

// hookMedianLimit is the ticket's bound on a median `agi hook read-guard` run (RIG-39).
const hookMedianLimit = 30 * time.Millisecond

// TestHookMedianRunTime defines how the hook's run time is measured: the built agi binary
// runs `agi hook read-guard` on the recorded deny case (a whole Read of a 350+ line file,
// case 001: stdin JSON, file stat and line count, JSON decision on stdout) hookTimingRuns
// times after three warm-up runs (the first doubles as the deny check), each timed from process start to exit, and the median
// must stay under hookMedianLimit. A Go binary starts in a few milliseconds, which leaves
// generous headroom for slow CI runners. Skipped with -short.
func TestHookMedianRunTime(t *testing.T) {
	if testing.Short() {
		t.Skip("timing test; skipped with -short")
	}
	bin := builtAgi(t)
	dir, cases := readGuardFixtures(t)
	c := cases[0]
	sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
	h := c.Hook
	stdin, cwd, env := hookfixtures.Expand(h.Stdin, sandbox), hookfixtures.Expand(h.Cwd, sandbox), hookfixtures.ExpandEnv(h.Env, sandbox)
	if code, out, _ := runAgiHook(t, bin, "read-guard", stdin, cwd, env); code != 0 || !strings.Contains(out, `"permissionDecision":"deny"`) {
		t.Fatalf("timing case %s is not a deny: code %d stdout %q", c.Name, code, out)
	}
	for range 2 {
		runAgiHook(t, bin, "read-guard", stdin, cwd, env)
	}
	times := make([]time.Duration, hookTimingRuns)
	for i := range times {
		start := time.Now()
		runAgiHook(t, bin, "read-guard", stdin, cwd, env)
		times[i] = time.Since(start)
	}
	slices.Sort(times)
	median := times[len(times)/2]
	t.Logf("agi hook read-guard: median %v, min %v, max %v over %d runs", median, times[0], times[len(times)-1], len(times))
	if median >= hookMedianLimit {
		t.Errorf("median run %v, want under %v", median, hookMedianLimit)
	}
}

// BenchmarkHookBinary times one `agi hook read-guard` process on the recorded deny case.
func BenchmarkHookBinary(b *testing.B) {
	bin := builtAgi(b)
	dir, cases := readGuardFixtures(b)
	c := cases[0]
	sandbox := hookfixtures.Sandbox(b, dir, c.Tree)
	h := c.Hook
	stdin, cwd, env := hookfixtures.Expand(h.Stdin, sandbox), hookfixtures.Expand(h.Cwd, sandbox), hookfixtures.ExpandEnv(h.Env, sandbox)
	for b.Loop() {
		runAgiHook(b, bin, "read-guard", stdin, cwd, env)
	}
}
