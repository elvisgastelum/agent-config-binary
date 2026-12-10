package hookcmd

import (
	"path/filepath"
	"runtime"

	"github.com/elvisgastelum/agent-config/internal/hookrun"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Scope says where a hook entry is installed.
type Scope int

// Hook scopes.
const (
	// ScopeUser entries call the fixed shim by absolute path.
	ScopeUser Scope = iota
	// ScopeProject entries call ProjectCommand and are committed for every teammate.
	ScopeProject
)

// ProjectCommand is the command of a project-scope hook entry, resolved on PATH.
const ProjectCommand = "agi"

// MinClaudeCodeVersion is the first Claude Code version with the hook "onFailure" field.
// agi doctor does not check it yet. Raise it if "args" turns out to be newer.
const MinClaudeCodeVersion = "2.1.295"

// InstallCommand installs agi on Linux and macOS.
const InstallCommand = "curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/main/install.sh | sh"

// WindowsInstallCommand installs agi on Windows, from Git Bash.
const WindowsInstallCommand = "git clone https://github.com/elvisgastelum/agent-config && cd agent-config && make install"

// InstallURL is the install documentation.
const InstallURL = "https://github.com/elvisgastelum/agent-config#install"

// goos is the target OS; tests replace it.
var goos = runtime.GOOS

// NotFoundLine is the line printed when no agi is found: the POSIX shim writes it to stderr
// and exits 2, and the Windows launcher (RIG-105) prints it and exits 2. On Windows it names
// the Git Bash install command.
func NotFoundLine() string {
	if goos == "windows" {
		return "agi: not found; install it from Git Bash with: " + WindowsInstallCommand + " (" + InstallURL + ")"
	}
	return notFoundPosix()
}

// notFoundPosix is the not-found line of the POSIX shim, whatever the target OS.
func notFoundPosix() string {
	return "agi: not found; install it with: " + InstallCommand + " (" + InstallURL + ")"
}

// IsGuardEvent reports whether event can block a tool call, so its hooks fail closed.
func IsGuardEvent(event string) bool {
	return event == "PreToolUse" || event == "PermissionRequest"
}

// ShimPath is the fixed user-scope command: <data dir>/bin/agi, with ".exe" on Windows.
func ShimPath(p paths.Paths) string {
	name := "agi"
	if goos == "windows" {
		name += ".exe"
	}
	return filepath.Join(p.DataDir(), "bin", name)
}

// Command is the hook entry's command for scope s.
func Command(p paths.Paths, s Scope) string {
	if s == ScopeProject {
		return ProjectCommand
	}
	return ShimPath(p)
}

// Implemented reports whether this build runs hook name. Until a guard is ported, install
// writes no entry for it: the entry would fail closed (exit 2) on every matched tool call.
func Implemented(name string) bool { return implemented(name) }

// implemented backs Implemented; AssumeImplemented replaces it.
var implemented = hookrun.Implemented

// AssumeImplemented makes Implemented report true for every hook name, for the rest of the
// process. Item tests that pin the entries each guard installs once it is ported call it from
// TestMain; the real-agi golden replay does not, so it checks what this build installs.
func AssumeImplemented() { implemented = func(string) bool { return true } }

// Args is the hook entry's argument vector: ["hook", name].
func Args(name string) []string { return []string{"hook", name} }

// OnFailure is "block" for guard events, so a failing guard blocks the tool call, and ""
// (unset) for every other event.
func OnFailure(event string) string {
	if IsGuardEvent(event) {
		return "block"
	}
	return ""
}

// Hook describes one agi hook entry in a Claude Code settings file.
type Hook struct {
	Runtime tiers.Runtime
	// Component and Item are copied to the op.
	Component, Item string
	// Settings is the settings file the entry is written to.
	Settings string
	// Event and Matcher place the entry in the settings file.
	Event, Matcher string
	// Name is the hook run by `agi hook <name>`.
	Name  string
	Scope Scope
}

// Op is the json-hook op for h. It is always exec form: Args is set and no shell is named.
func (h Hook) Op(p paths.Paths) manifest.Op {
	return manifest.Op{
		Kind:      manifest.KindJSONHook,
		Runtime:   h.Runtime,
		Component: h.Component,
		Path:      h.Settings,
		Label:     "hook " + h.Name,
		Item:      h.Item,
		Event:     h.Event,
		Matcher:   h.Matcher,
		Command:   Command(p, h.Scope),
		Args:      Args(h.Name),
		OnFailure: OnFailure(h.Event),
	}
}
