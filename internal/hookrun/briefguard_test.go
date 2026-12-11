package hookrun

import (
	"bytes"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

func skipWindowsGap(t *testing.T, name string) {
	t.Helper()
	if runtime.GOOS == "windows" && hookfixtures.BriefGuardWindowsGaps[name] {
		t.Skip(hookfixtures.BriefGuardWindowsGapReason)
	}
}

// TestRunReplaysBriefGuard runs every recorded brief-guard hook run through the dispatcher.
func TestRunReplaysBriefGuard(t *testing.T) {
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, "brief-guard")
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
			skipWindowsGap(t, c.Name)
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			var out, errb bytes.Buffer
			code := Run("brief-guard", Request{
				Stdin:  strings.NewReader(hookfixtures.Expand(h.Stdin, sandbox)),
				Stdout: &out,
				Stderr: &errb,
				Env:    func(name string) string { return hookfixtures.Expand(h.Env[name], sandbox) },
				Getwd:  func() (string, error) { return hookfixtures.Expand(h.Cwd, sandbox), nil },
			})
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out.String() != want || errb.String() != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out.String(), errb.String(), h.ExitCode, want, h.Stderr)
			}
		})
	}
	if runs == 0 {
		t.Fatal("no brief-guard hook runs recorded")
	}
}
