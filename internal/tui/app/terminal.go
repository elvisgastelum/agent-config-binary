package tuiapp

import (
	"os"
	"runtime"

	"github.com/mattn/go-isatty"
	"golang.org/x/term"
)

// MinttyMessage is what bare agi prints under mintty, where the TUI cannot run.
const MinttyMessage = "error: the TUI can't run in mintty, Git Bash's own window: it needs a Windows console.\nOpen agi in Windows Terminal (its Git Bash profile works), PowerShell or Command Prompt,\nor run it through winpty here: winpty agi\nCommands work in any window; run agi --help for the list.\n"

// Console reports what kind of stdio the process has. The TUI reads keys in raw mode, which
// needs a console.
type Console interface {
	// StdioIsConsole reports whether stdin and stdout are both a console (a Windows console or
	// a Unix terminal).
	StdioIsConsole() bool
	// StdioIsMSYSPty reports whether stdin and stdout are both Cygwin/MSYS pty pipes (mintty's).
	StdioIsMSYSPty() bool
}

// StdioConsole is the process's own stdin and stdout.
type StdioConsole struct{}

// StdioIsConsole reports whether stdin and stdout are both a console.
func (StdioConsole) StdioIsConsole() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// StdioIsMSYSPty reports whether stdin and stdout are both Cygwin/MSYS pty pipes.
func (StdioConsole) StdioIsMSYSPty() bool {
	return isatty.IsCygwinTerminal(os.Stdin.Fd()) && isatty.IsCygwinTerminal(os.Stdout.Fd())
}

// Terminal is the host the TUI would run in.
type Terminal struct {
	GOOS    string
	Console Console
}

// NewTerminal describes the running process's terminal.
func NewTerminal() Terminal {
	return Terminal{GOOS: runtime.GOOS, Console: StdioConsole{}}
}

// Mintty reports whether agi runs in mintty (Git Bash, MSYS2 and Cygwin's window). Mintty gives
// a program pty pipes, not a console. A plain pipe or redirect (agi | cat) is not mintty and
// keeps the help path; Windows Terminal and conhost are consoles.
func (t Terminal) Mintty() bool {
	if t.GOOS != "windows" {
		return false
	}
	return !t.Console.StdioIsConsole() && t.Console.StdioIsMSYSPty()
}
