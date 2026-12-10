package cli

import (
	"testing"

	"github.com/spf13/cobra"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

// withTerminal makes the no-argument branch see a terminal and records runTUI calls.
func withTerminal(t *testing.T, isTTY bool, code error) *int {
	t.Helper()
	oldTTY, oldMintty, oldRun := stdioIsTerminal, stdioIsMintty, runTUI
	t.Cleanup(func() { stdioIsTerminal, stdioIsMintty, runTUI = oldTTY, oldMintty, oldRun })
	calls := 0
	stdioIsTerminal = func() bool { return isTTY }
	stdioIsMintty = func() bool { return false }
	runTUI = func(*cobra.Command) error { calls++; return code }
	return &calls
}

func TestNoArgsInATerminalOpensTheTUI(t *testing.T) {
	contentEnv(t)
	calls := withTerminal(t, true, nil)
	code, out, errs := run()
	if code != ExitOK || out != "" || errs != "" || *calls != 1 {
		t.Errorf("code=%d stdout=%q stderr=%q calls=%d", code, out, errs, *calls)
	}
}

func TestTUICtrlCExitsCancelled(t *testing.T) {
	contentEnv(t)
	withTerminal(t, true, exitPrinted(ExitCancelled))
	if code, _, errs := run(); code != ExitCancelled || errs != "" {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}

func TestNoArgsWithoutATerminalKeepsHelp(t *testing.T) {
	contentEnv(t)
	calls := withTerminal(t, false, nil)
	if code, _, _ := run(); code != ExitUsage || *calls != 0 {
		t.Errorf("code=%d calls=%d", code, *calls)
	}
}

func TestNoArgsInMinttyPrintsWhatToRunInstead(t *testing.T) {
	contentEnv(t)
	calls := withTerminal(t, false, nil)
	stdioIsMintty = func() bool { return true }
	code, out, errs := run()
	if code != ExitUsage || out != "" || errs != tuiapp.MinttyMessage || *calls != 0 {
		t.Errorf("code=%d stdout=%q stderr=%q calls=%d", code, out, errs, *calls)
	}
}

func TestUnknownCommandInATerminalIsStillAUsageError(t *testing.T) {
	contentEnv(t)
	calls := withTerminal(t, true, nil)
	if code, _, _ := run("nope"); code != ExitUsage || *calls != 0 {
		t.Errorf("code=%d calls=%d", code, *calls)
	}
}
