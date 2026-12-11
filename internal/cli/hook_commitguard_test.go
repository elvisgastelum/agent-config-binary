package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
	"github.com/elvisgastelum/agent-config/internal/hookrun"
	"github.com/elvisgastelum/agent-config/internal/hooks/commitguard"
)

// commitGuardFixtures returns the recorded commit-guard cases that have a hook run.
func commitGuardFixtures(t testing.TB) (string, []hookfixtures.Case) {
	t.Helper()
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, commitguard.Name)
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
		t.Fatal("no commit-guard hook runs recorded")
	}
	return dir, cases
}

// hookRequest is a dispatcher request with the recorded environment and working directory.
func hookRequest(stdin, cwd string, env map[string]string, sandbox string) (hookrun.Request, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return hookrun.Request{
		Stdin: strings.NewReader(stdin), Stdout: &out, Stderr: &errb,
		Env:   func(name string) string { return hookfixtures.Expand(env[name], sandbox) },
		Getwd: func() (string, error) { return cwd, nil },
	}, &out, &errb
}

// TestHookReplaysCommitGuard runs every recorded commit-guard hook run through the dispatcher
// and through `agi hook commit-guard` in process (the cobra command), and checks stdout,
// stderr and the exit code, and that the run wrote nothing under HOME.
func TestHookReplaysCommitGuard(t *testing.T) {
	dir, cases := commitGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			stdin, cwd := hookfixtures.Expand(h.Stdin, sandbox), hookfixtures.Expand(h.Cwd, sandbox)
			want := hookfixtures.Expand(h.Stdout, sandbox)

			req, out, errb := hookRequest(stdin, cwd, h.Env, sandbox)
			if code := hookrun.Run(commitguard.Name, req); code != h.ExitCode || out.String() != want || errb.String() != h.Stderr {
				t.Errorf("dispatcher %s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errb, h.ExitCode, want, h.Stderr)
			}

			home := filepath.Join(sandbox, "home")
			if v, ok := h.Env["HOME"]; ok {
				home = hookfixtures.Expand(v, sandbox)
			}
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home) // the home directory on Windows (paths.Windows)
			for _, k := range []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR"} {
				t.Setenv(k, "")
			}
			t.Chdir(cwd)
			withStdin(t, stdin)
			code, stdout, stderr := run("hook", commitguard.Name)
			if code != h.ExitCode || stdout != want || stderr != h.Stderr {
				t.Errorf("cobra %s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, stdout, stderr, h.ExitCode, want, h.Stderr)
			}
			if entries, err := os.ReadDir(filepath.Join(sandbox, "home")); err != nil || len(entries) != 0 {
				t.Errorf("hook wrote under HOME: %v %v", entries, err)
			}
		})
	}
}

// TestHookBinaryReplaysCommitGuard runs every recorded commit-guard hook run through the built
// agi binary, with the recorded environment and working directory.
func TestHookBinaryReplaysCommitGuard(t *testing.T) {
	bin := builtAgi(t)
	dir, cases := commitGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			code, out, errs := runAgiHook(t, bin, commitguard.Name, hookfixtures.Expand(h.Stdin, sandbox),
				hookfixtures.Expand(h.Cwd, sandbox), hookfixtures.ExpandEnv(h.Env, sandbox))
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out != want || errs != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errs, h.ExitCode, want, h.Stderr)
			}
		})
	}
}
