package cli

import (
	"os"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"

	// The flows the app opens register themselves in init.
	_ "github.com/elvisgastelum/agent-config/internal/tui/admin"
	_ "github.com/elvisgastelum/agent-config/internal/tui/catalog"
	_ "github.com/elvisgastelum/agent-config/internal/tui/ladder"
	_ "github.com/elvisgastelum/agent-config/internal/tui/macfix"
)

// stdioIsTerminal reports whether stdin and stdout are both a terminal, as TS checks
// process.stdin.isTTY && process.stdout.isTTY before opening the TUI.
var stdioIsTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// stdioIsMintty reports whether agi runs in mintty (Git Bash's own window), where the TUI
// cannot open; a seam for tests, like stdioIsTerminal.
var stdioIsMintty = func() bool {
	return tuiapp.NewTerminal().Mintty()
}

// runTUI opens the full-screen app on the terminal; results go to stdout after it quits.
var runTUI = func(cmd *cobra.Command) error {
	a := newApp(cmd)
	code, err := tuiapp.Run(tuiapp.Options{
		App:    a,
		Getenv: a.Paths().Var,
		In:     os.Stdin,
		Out:    os.Stdout,
		Stdout: cmd.OutOrStdout(),
	})
	if err != nil {
		return err
	}
	if code == tuiapp.ExitCancelled {
		return exitPrinted(ExitCancelled)
	}
	return nil
}
