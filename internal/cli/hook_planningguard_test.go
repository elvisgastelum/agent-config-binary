package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

func planningGuardFixtures(t testing.TB) (string, []hookfixtures.Case) {
	t.Helper()
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, "planning-guard")
	if err != nil {
		t.Fatal(err)
	}
	var cases []hookfixtures.Case
	for _, c := range suite.Cases {
		if c.Hook != nil {
			cases = append(cases, c)
		}
	}
	if len(cases) != 248 {
		t.Fatalf("%d planning-guard hook runs recorded, want 248", len(cases))
	}
	return dir, cases
}

// TestHookReplaysPlanningGuard runs every recorded planning-guard hook run through `agi hook
// planning-guard` in process (the cobra command) with the recorded environment and working
// directory, and checks stdout, stderr and the exit code, and that the run wrote nothing under
// HOME: no preflight, notice or config write.
func TestHookReplaysPlanningGuard(t *testing.T) {
	dir, cases := planningGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			for k, v := range h.Env {
				t.Setenv(k, hookfixtures.Expand(v, sandbox))
			}
			for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR"} {
				t.Setenv(k, "")
			}
			t.Chdir(hookfixtures.Expand(h.Cwd, sandbox))
			withStdin(t, hookfixtures.Expand(h.Stdin, sandbox))
			code, out, errs := run("hook", "planning-guard")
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

// TestHookBinaryReplaysPlanningGuard runs every recorded planning-guard hook run through the
// built agi binary, with the recorded environment (plus PATH, which the recording leaves out
// and git needs) and working directory, and checks stdout, stderr and the process exit code.
func TestHookBinaryReplaysPlanningGuard(t *testing.T) {
	bin := builtAgi(t)
	dir, cases := planningGuardFixtures(t)
	path := "PATH=" + paths.FromOS().Var("PATH")
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			env := append(hookfixtures.ExpandEnv(h.Env, sandbox), path)
			code, out, errs := runAgiHook(t, bin, "planning-guard", hookfixtures.Expand(h.Stdin, sandbox),
				hookfixtures.Expand(h.Cwd, sandbox), env)
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out != want || errs != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errs, h.ExitCode, want, h.Stderr)
			}
		})
	}
}
