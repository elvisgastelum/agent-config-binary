package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// fixTUI replaces the terminal check and the full-screen app; it returns how often the app opened.
func fixTUI(t *testing.T, terminal bool, result error) *int {
	t.Helper()
	oldTerm, oldRun := fixTerminal, runFixTUI
	t.Cleanup(func() { fixTerminal, runFixTUI = oldTerm, oldRun })
	opened := new(int)
	fixTerminal = func(*cobra.Command) bool { return terminal }
	runFixTUI = func(*cobra.Command) error { *opened++; return result }
	return opened
}

func TestFixClaudeCodeOpensTUIInTerminal(t *testing.T) {
	e := newFixEnv(t, true)
	opened := fixTUI(t, true, nil)
	code, out, errs := e.run(failingReader{t}, "fix-claude-code")
	if code != ExitOK || *opened != 1 || out != "" || errs != "" {
		t.Errorf("code %d, opened %d, out %q, err %q", code, *opened, out, errs)
	}
	if len(e.mac.calls) != 0 {
		t.Errorf("calls = %v", e.mac.calls)
	}
}

func TestFixClaudeCodeTUICancelExits130(t *testing.T) {
	e := newFixEnv(t, true)
	opened := fixTUI(t, true, exitPrinted(ExitCancelled))
	code, out, errs := e.run(failingReader{t}, "fix-claude-code")
	if code != ExitCancelled || *opened != 1 || out != "" || errs != "" {
		t.Errorf("code %d, opened %d, out %q, err %q", code, *opened, out, errs)
	}
}

func TestFixClaudeCodeWithoutTerminalIsUsageError(t *testing.T) {
	e := newFixEnv(t, true)
	opened := fixTUI(t, false, nil)
	code, _, errs := e.run(failingReader{t}, "fix-claude-code")
	if code != ExitUsage || *opened != 0 || !strings.Contains(errs, "no terminal for the picker") {
		t.Errorf("code %d, opened %d, err %q", code, *opened, errs)
	}
}

func TestFixClaudeCodeFlagWithoutTargetSkipsTUI(t *testing.T) {
	e := newFixEnv(t, true)
	opened := fixTUI(t, true, nil)
	code, _, errs := e.run(failingReader{t}, "fix-claude-code", "--binary", "x")
	if code != ExitUsage || *opened != 0 || !strings.Contains(errs, "expects diagnose, fix or remote") {
		t.Errorf("code %d, opened %d, err %q", code, *opened, errs)
	}
}

func TestFixDepsWiresTheFakes(t *testing.T) {
	e := newFixEnv(t, true)
	a := app.New(paths.FromOS())
	deps := fixDeps(a)
	if deps.System() != e.mac || !deps.Supported {
		t.Errorf("system %v, supported %v", deps.System(), deps.Supported)
	}
	if deps.SSH(io.Discard, io.Discard) != e.ssh {
		t.Error("ssh is not the fake")
	}
	if hosts := deps.Hosts(); len(hosts) != 0 {
		t.Errorf("hosts = %v", hosts)
	}
	if deps.PasswordFile == nil {
		t.Error("no password file reader")
	}
}
