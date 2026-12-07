// Package hookrun dispatches `agi hook <name>`: it looks the name up in a registry of guard
// handlers and runs the one it finds with the hook's stdin, stdout, stderr and environment.
//
// Each guard lives in its own package under internal/hooks/<name> and is registered by its own
// file in this package (see readguard.go), so porting a guard adds one file here and touches
// no shared line. A name in Known that has no handler yet fails closed with exit 2, and
// Implemented tells the installer not to write hook entries for it.
package hookrun

import (
	"fmt"
	"io"
	"slices"
	"strings"
)

// ExitBlock is the exit code Claude Code treats as a block from a PreToolUse hook.
const ExitBlock = 2

// Known lists every hook name agi installs entries for, implemented or not.
var Known = []string{"brief-guard", "commit-guard", "planning-guard", "read-guard"}

// Request is one hook run.
type Request struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Env looks up an environment variable; "" means unset.
	Env func(name string) string
	// Getwd returns the process working directory.
	Getwd func() (string, error)
}

// Handler runs one hook and returns its exit code.
type Handler func(Request) int

var handlers = map[string]Handler{}

// Register adds the handler for a hook name. It panics on an unknown or duplicate name, so a
// mistake shows on the first test run.
func Register(name string, h Handler) {
	if !slices.Contains(Known, name) {
		panic("hookrun: register unknown hook " + name)
	}
	if _, dup := handlers[name]; dup {
		panic("hookrun: hook registered twice: " + name)
	}
	handlers[name] = h
}

// Implemented reports whether this build has a handler for name.
func Implemented(name string) bool {
	_, ok := handlers[name]
	return ok
}

// Run runs hook name and returns the process exit code. An unknown name, and a known one
// with no handler in this build, write an error to stderr and fail closed with ExitBlock.
func Run(name string, req Request) int {
	h, ok := handlers[name]
	if ok {
		return h(req)
	}
	if slices.Contains(Known, name) {
		_, _ = fmt.Fprintf(req.Stderr, "error: agi hook %s is not implemented in this build\n", name)
	} else {
		_, _ = fmt.Fprintf(req.Stderr, "error: unknown hook %q (known: %s)\n", name, strings.Join(Known, ", "))
	}
	return ExitBlock
}
