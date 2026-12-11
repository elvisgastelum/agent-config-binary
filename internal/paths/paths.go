// Package paths resolves every location agent-config reads or writes from HOME and XDG
// variables, so tests (and CLAUDE_CONFIG_DIR users) can point it elsewhere. It is the only
// package that may read the process environment; see PathEnvVars.
package paths

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Platform maps path joining and the home directory onto an operating system's conventions.
type Platform struct {
	Name string
	Join func(elem ...string) string
	// HomeVar is the environment variable that holds the home directory; "" means HOME.
	HomeVar string
}

// Posix returns the POSIX platform, joining with path/filepath on this build.
func Posix() Platform {
	return Platform{Name: "posix", Join: filepath.Join, HomeVar: "HOME"}
}

// Windows returns the Windows platform (docs/windows.md): the home directory is USERPROFILE
// (HOME is ignored) and paths join with a backslash. On a Windows build it joins with
// path/filepath; elsewhere with windowsJoin, so its mapping can be tested on any OS.
func Windows() Platform {
	join := windowsJoin
	if runtime.GOOS == "windows" {
		join = filepath.Join
	}
	return Platform{Name: "windows", Join: join, HomeVar: "USERPROFILE"}
}

// Current returns the platform of the running operating system.
func Current() Platform {
	if runtime.GOOS == "windows" {
		return Windows()
	}
	return Posix()
}

// windowsJoin joins non-empty elements with a backslash, turns forward slashes into
// backslashes, and collapses repeated separators, keeping a leading UNC "\\" and a drive
// root's "C:\". It does not resolve "." or ".." like filepath.Join on Windows does.
func windowsJoin(elem ...string) string {
	parts := make([]string, 0, len(elem))
	for _, e := range elem {
		if e != "" {
			parts = append(parts, e)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	s := strings.ReplaceAll(strings.Join(parts, `\`), "/", `\`)
	prefix := ""
	if strings.HasPrefix(s, `\\`) {
		prefix, s = `\`, s[1:]
	}
	for strings.Contains(s, `\\`) {
		s = strings.ReplaceAll(s, `\\`, `\`)
	}
	if len(s) > 1 && strings.HasSuffix(s, `\`) && !(len(s) == 3 && s[1] == ':') {
		s = strings.TrimSuffix(s, `\`)
	}
	return prefix + s
}

// LegacyName is the tool's name before it was renamed to agent-config. It only names
// older-layout directories for detection; nothing resolves a path from it.
const LegacyName = "model-ladder"

// LegacySettingPrefix prefixes the pre-rename environment variables. They are only listed
// (see LegacySettings), never read as settings.
const LegacySettingPrefix = "MODEL_LADDER_"

// PathEnvVars are the environment variables only this package may read.
var PathEnvVars = []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "PI_CODING_AGENT_DIR"}

// RuntimeBin is the runtime's CLI binary, used only to report whether it is installed.
var RuntimeBin = map[tiers.Runtime]string{
	tiers.Claude:   "claude",
	tiers.OpenCode: "opencode",
	tiers.Codex:    "codex",
	tiers.Pi:       "pi",
}

// Paths resolves locations from a captured environment.
type Paths struct {
	env      map[string]string
	platform Platform
	homeDir  func() string
}

// StatePaths holds the state directory and the files inside it.
type StatePaths struct {
	Dir      string
	Manifest string
	Backups  string
}

// LegacyDirs holds where the pre-rename tool kept its state and configuration.
type LegacyDirs struct {
	State  string
	Config string
}

// New builds Paths from env (copied) and platform. homeDir is the fallback when the
// platform's home variable (HOME, or USERPROFILE on Windows) is empty, like os.homedir() in
// the TypeScript tool; nil means "".
func New(env map[string]string, platform Platform, homeDir func() string) Paths {
	cp := make(map[string]string, len(env))
	for k, v := range env {
		cp[k] = v
	}
	return Paths{env: cp, platform: platform, homeDir: homeDir}
}

// FromOS builds Paths from the process environment on the running OS's platform. It is the only
// place that reads the process environment and the OS user database.
func FromOS() Paths {
	env := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return New(env, Current(), func() string {
		if u, err := user.Current(); err == nil {
			return u.HomeDir
		}
		return ""
	})
}

// get follows the TypeScript `||` semantics: an empty value is unset.
func (p Paths) get(name string) string { return p.env[name] }

func (p Paths) join(elem ...string) string { return p.platform.Join(elem...) }

// Home returns the platform's home variable (HOME, or USERPROFILE on Windows), falling back
// to the injected home directory.
func (p Paths) Home() string {
	name := p.platform.HomeVar
	if name == "" {
		name = "HOME"
	}
	if h := p.get(name); h != "" {
		return h
	}
	if p.homeDir == nil {
		return ""
	}
	return p.homeDir()
}

// Var returns the captured environment variable name, or "" when unset. Only `agi hook`
// reads raw variables, for the guards' AGENT_CONFIG_* and pre-rename MODEL_LADDER_* settings;
// the TUI, for its display mode (ACCESSIBLE, TERM, NO_COLOR); the start-up detection of a
// TypeScript install, for PATH; and self-update, for AGI_RELEASE_BASE_URL, GOBIN and GOPATH.
func (p Paths) Var(name string) string { return p.get(name) }

// Environ returns the captured environment as sorted KEY=value pairs, for a child process
// that must run with it: the planning guard's `git rev-parse`, which drops GIT_* first.
func (p Paths) Environ() []string {
	env := make([]string, 0, len(p.env))
	for k, v := range p.env {
		env = append(env, k+"="+v)
	}
	sort.Strings(env)
	return env
}

// Setting returns AGENT_CONFIG_<name>, or "" when unset or empty. Deliberate divergence
// from the TypeScript src/paths.ts setting(), it does NOT fall back to MODEL_LADDER_<name>.
func (p Paths) Setting(name string) string { return p.get("AGENT_CONFIG_" + name) }

// LegacySettings lists the sorted names of non-empty MODEL_LADDER_* variables, so older
// layouts can be detected. Nothing resolves a value from them.
func (p Paths) LegacySettings() []string {
	names := []string{}
	for k, v := range p.env {
		if strings.HasPrefix(k, LegacySettingPrefix) && v != "" {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	return names
}

func (p Paths) stateRoot() string {
	if v := p.get("XDG_STATE_HOME"); v != "" {
		return v
	}
	return p.join(p.Home(), ".local", "state")
}

func (p Paths) configRoot() string {
	if v := p.get("XDG_CONFIG_HOME"); v != "" {
		return v
	}
	return p.join(p.Home(), ".config")
}

func (p Paths) dataRoot() string {
	if v := p.get("XDG_DATA_HOME"); v != "" {
		return v
	}
	return p.join(p.Home(), ".local", "share")
}

// DataDir is where agent-config keeps files that are neither state nor configuration, such
// as the fixed hook shim: $XDG_DATA_HOME/agent-config, default ~/.local/share/agent-config.
func (p Paths) DataDir() string { return p.join(p.dataRoot(), "agent-config") }

// StatePaths returns the state directory, manifest and backups locations.
func (p Paths) StatePaths() StatePaths {
	dir := p.join(p.stateRoot(), "agent-config")
	return StatePaths{Dir: dir, Manifest: p.join(dir, "manifest.json"), Backups: p.join(dir, "backups")}
}

// BriefsDir is where the brief action leaves the briefs it writes.
func (p Paths) BriefsDir() string { return p.join(p.StatePaths().Dir, "briefs") }

// ConfigPath is the agent-config configuration file.
func (p Paths) ConfigPath() string { return p.join(p.configRoot(), "agent-config", "config.json") }

// LegacyDirs is where the pre-rename tool kept its state and configuration.
func (p Paths) LegacyDirs() LegacyDirs {
	return LegacyDirs{State: p.join(p.stateRoot(), LegacyName), Config: p.join(p.configRoot(), LegacyName)}
}

// ClaudeDir is CLAUDE_CONFIG_DIR as given, or ~/.claude.
func (p Paths) ClaudeDir() string {
	if v := p.get("CLAUDE_CONFIG_DIR"); v != "" {
		return v
	}
	return p.join(p.Home(), ".claude")
}

// ClaudeJSONPath is where Claude Code keeps user-scope MCP servers: .claude.json, beside
// (not inside) ~/.claude.
func (p Paths) ClaudeJSONPath() string {
	if v := p.get("CLAUDE_CONFIG_DIR"); v != "" {
		return p.join(v, ".claude.json")
	}
	return p.join(p.Home(), ".claude.json")
}

// OpencodeDir is the OpenCode configuration directory.
func (p Paths) OpencodeDir() string { return p.join(p.configRoot(), "opencode") }

// CodexDir is CODEX_HOME as given, or ~/.codex.
func (p Paths) CodexDir() string {
	if v := p.get("CODEX_HOME"); v != "" {
		return v
	}
	return p.join(p.Home(), ".codex")
}

// PiDir is PI_CODING_AGENT_DIR as given, or ~/.pi/agent.
func (p Paths) PiDir() string {
	if v := p.get("PI_CODING_AGENT_DIR"); v != "" {
		return v
	}
	return p.join(p.Home(), ".pi", "agent")
}

// RuntimeDir is the directory whose presence means the runtime is set up on this machine;
// it is "" for an unknown runtime.
func (p Paths) RuntimeDir(runtime tiers.Runtime) string {
	switch runtime {
	case tiers.Claude:
		return p.ClaudeDir()
	case tiers.OpenCode:
		return p.OpencodeDir()
	case tiers.Codex:
		return p.CodexDir()
	case tiers.Pi:
		return p.PiDir()
	}
	return ""
}
