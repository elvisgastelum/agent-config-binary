package hookrun

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// TestRunReplaysPlanningGuard runs every recorded planning-guard hook run through the
// dispatcher, Run("planning-guard", ...), with the recorded environment and working directory.
// The registration reads the whole environment for git from the process, so the recorded
// variables are set on it.
func TestRunReplaysPlanningGuard(t *testing.T) {
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, "planning-guard")
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	for _, c := range suite.Cases {
		if c.Hook == nil {
			continue
		}
		runs++
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			for k, v := range h.Env {
				t.Setenv(k, hookfixtures.Expand(v, sandbox))
			}
			t.Chdir(hookfixtures.Expand(h.Cwd, sandbox))
			var out, errb bytes.Buffer
			code := Run("planning-guard", Request{
				Stdin:  strings.NewReader(hookfixtures.Expand(h.Stdin, sandbox)),
				Stdout: &out,
				Stderr: &errb,
				Env:    paths.FromOS().Var,
				Getwd:  os.Getwd,
			})
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out.String() != want || errb.String() != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out.String(), errb.String(), h.ExitCode, want, h.Stderr)
			}
		})
	}
	if runs != 248 {
		t.Errorf("%d hook runs replayed, want 248", runs)
	}
}
