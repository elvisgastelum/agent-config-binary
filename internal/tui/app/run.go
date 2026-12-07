package tuiapp

import (
	"errors"
	"fmt"
	"io"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
)

// AccessibleEnv is the environment variable that turns on accessible mode (any value but ""
// and "0"), as TERM=dumb does.
const AccessibleEnv = "ACCESSIBLE"

// Mode reads the display mode from the environment: accessible under ACCESSIBLE or TERM=dumb,
// color unless accessible or NO_COLOR is set (https://no-color.org).
func Mode(getenv func(string) string) (accessible, color bool) {
	if v := getenv(AccessibleEnv); v != "" && v != "0" {
		accessible = true
	}
	if getenv("TERM") == "dumb" {
		accessible = true
	}
	return accessible, !accessible && getenv("NO_COLOR") == ""
}

// Options configures Run.
type Options struct {
	App *app.App
	// Getenv reads the display mode (see Mode).
	Getenv func(string) string
	// In and Out are the terminal; Stdout gets the results after quit.
	In     io.Reader
	Out    io.Writer
	Stdout io.Writer
	// Entries overrides DefaultEntries.
	Entries []Entry
	// Start opens the app straight on this flow, without the main menu (NewStandalone).
	Start func(env *Env) Flow
	// ProgramOptions are added after the shell's own, for tests.
	ProgramOptions []tea.ProgramOption
}

// Run runs the app until it quits, then prints every reported result and the closing line to
// Stdout, and returns the exit code: 0, or 130 on Ctrl+C.
func Run(opts Options) (int, error) {
	accessible, color := Mode(opts.Getenv)
	env := &Env{App: opts.App, Accessible: accessible, Color: color}
	m := New(env, opts.Entries)
	if opts.Start != nil {
		m = NewStandalone(env, opts.Start)
	}
	popts := []tea.ProgramOption{tea.WithInput(opts.In), tea.WithOutput(opts.Out)}
	if !accessible {
		popts = append(popts, tea.WithAltScreen())
	}
	popts = append(popts, opts.ProgramOptions...)
	if _, err := tea.NewProgram(m, popts...).Run(); err != nil {
		// An outside SIGINT ends the program like Ctrl+C.
		if !errors.Is(err, tea.ErrInterrupted) {
			return 1, err
		}
		m.code = ExitCancelled
	}
	PrintResults(opts.Stdout, m)
	return m.ExitCode(), nil
}

// PrintResults writes the results after quit, then "Done." or "Cancelled." like the TS outro.
func PrintResults(w io.Writer, m *Model) {
	for _, l := range m.Env().Results() {
		_, _ = fmt.Fprintln(w, l)
	}
	if m.ExitCode() == ExitCancelled {
		_, _ = fmt.Fprintln(w, "Cancelled.")
		return
	}
	_, _ = fmt.Fprintln(w, "Done.")
}
