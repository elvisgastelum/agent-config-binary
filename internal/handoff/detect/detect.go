// Package detect finds what an older agent-config leaves on a machine: a layout older than
// 0.26, which agi refuses, and a TypeScript 0.26 install that agi has not taken over yet.
// Every function is read-only and never fails a command.
package detect

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// TSInstallCommand updates the TypeScript install to v0.26.0, the oldest layout agi takes over.
const TSInstallCommand = "curl -fsSL https://raw.githubusercontent.com/elvisgastelum/agent-config/v0.26.0/install.sh | AGENT_CONFIG_REF=v0.26.0 bash"

// GoInstallCommand installs agi with the Go installer.
const GoInstallCommand = hookcmd.InstallCommand

// FinishCommand finishes taking over a TypeScript install.
const FinishCommand = "agi finish-upgrade"

// CheckName is the name of the doctor line about a TypeScript install.
const CheckName = "typescript install"

// delegationMarker is a delegation marker, not an install setting.
const delegationMarker = "MODEL_LADDER_DELEGATED"

// maxWrapperSize bounds how much of a candidate wrapper is read.
const maxWrapperSize = 64 << 10

// goos is runtime.GOOS; tests set it to read wrappers as another OS would.
var goos = runtime.GOOS

// gitBashDrive is a Git Bash drive path: /c or /c/rest.
var gitBashDrive = regexp.MustCompile(`^/([A-Za-z])(?:/(.*))?$`)

// wrapperPath turns a path exported by a wrapper into a native one. On Windows a TypeScript
// install made under Git Bash exports /c/rest, which is C:\rest; other paths are kept.
func wrapperPath(s string) string {
	if goos != "windows" {
		return s
	}
	if m := gitBashDrive.FindStringSubmatch(s); m != nil {
		return strings.ToUpper(m[1]) + `:\` + strings.ReplaceAll(m[2], "/", `\`)
	}
	return s
}

// OlderLayout is what an agent-config layout older than 0.26 leaves (decision legacy).
type OlderLayout struct {
	// Dirs are the existing pre-rename config and state directories, in that order.
	Dirs []string
	// Env names the MODEL_LADDER_* settings set, without the delegation marker.
	Env []string
	// InstallHome is the pre-rename install directory when it exists, else "".
	InstallHome string
}

// Found reports whether any older-layout leftover exists.
func (l OlderLayout) Found() bool {
	return len(l.Dirs) > 0 || len(l.Env) > 0 || l.InstallHome != ""
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// FindOlderLayout looks for the pre-rename directories, settings and install directory. It
// only reads.
func FindOlderLayout(p paths.Paths) OlderLayout {
	var l OlderLayout
	legacy := p.LegacyDirs()
	for _, d := range []string{legacy.Config, legacy.State} {
		if exists(d) {
			l.Dirs = append(l.Dirs, d)
		}
	}
	for _, name := range p.LegacySettings() {
		if name != delegationMarker {
			l.Env = append(l.Env, name)
		}
	}
	if home := p.Home(); home != "" {
		install := filepath.Join(home, ".local", "share", paths.LegacyName)
		if exists(install) {
			l.InstallHome = install
		}
	}
	return l
}

// Message is the refusal text: several lines, ending with a newline.
func (l OlderLayout) Message(tildify func(string) string) string {
	var found []string
	for _, d := range l.Dirs {
		found = append(found, tildify(d))
	}
	found = append(found, l.Env...)
	if l.InstallHome != "" {
		found = append(found, tildify(l.InstallHome))
	}
	var b strings.Builder
	b.WriteString("error: this is an agent-config layout older than 0.26, which agi does not migrate; nothing was changed.\n")
	b.WriteString("  found: " + strings.Join(found, ", ") + "\n")
	if len(l.Env) > 0 {
		b.WriteString("  fix: unset " + strings.Join(l.Env, " ") + "\n")
	}
	var aside []string
	for _, d := range l.Dirs {
		aside = append(aside, tildify(d))
	}
	if l.InstallHome != "" {
		aside = append(aside, tildify(l.InstallHome))
	}
	if len(aside) > 0 {
		b.WriteString("  fix: if the TypeScript install is already 0.26, move these aside: " + strings.Join(aside, " ") + "\n")
		b.WriteString("  fix: else update the TypeScript install to v0.26.0:\n")
	} else {
		b.WriteString("  fix: update the TypeScript install to v0.26.0:\n")
	}
	b.WriteString("    " + TSInstallCommand + "\n")
	b.WriteString("  then install agi with the Go installer:\n")
	b.WriteString("    " + GoInstallCommand + "\n")
	return b.String()
}

// TSInstall is what a TypeScript 0.26 install that agi has not taken over leaves.
type TSInstall struct {
	// TSRecords counts manifest records stamped with a TypeScript-era version.
	TSRecords int
	// NodeHooks counts records whose command runs node or a .mjs file.
	NodeHooks int
	// Checkout is the TypeScript checkout directory, "" when none.
	Checkout string
	// Wrappers are the TypeScript wrapper paths found, sorted and unique.
	Wrappers []string
}

// Found reports whether any TypeScript leftover exists.
func (t TSInstall) Found() bool {
	return t.TSRecords > 0 || t.NodeHooks > 0 || t.Checkout != "" || len(t.Wrappers) > 0
}

// Summary lists what was found in one line, without a trailing newline.
func (t TSInstall) Summary(tildify func(string) string) string {
	var parts []string
	if t.TSRecords > 0 {
		parts = append(parts, count(t.TSRecords, "record", "records")+" from the TypeScript CLI")
	}
	if t.NodeHooks > 0 {
		parts = append(parts, count(t.NodeHooks, "node hook command", "node hook commands"))
	}
	if t.Checkout != "" {
		parts = append(parts, "checkout "+tildify(t.Checkout))
	}
	if len(t.Wrappers) > 0 {
		w := make([]string, len(t.Wrappers))
		for i, s := range t.Wrappers {
			w[i] = tildify(s)
		}
		parts = append(parts, "wrappers "+strings.Join(w, " "))
	}
	return strings.Join(parts, ", ")
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// Notice is the one-line start-up notice, with a trailing newline.
func (t TSInstall) Notice(tildify func(string) string) string {
	return "agent-config: notice: a TypeScript agent-config install is not taken over yet (" +
		t.Summary(tildify) + "); run `" + FinishCommand + "` to finish the upgrade\n"
}

// Tildify replaces a leading home directory with "~".
func Tildify(p paths.Paths) func(string) string {
	return func(path string) string {
		home := p.Home()
		if home == "" {
			return path
		}
		if strings.HasPrefix(path, home+"/") || strings.HasPrefix(path, home+`\`) {
			return "~" + path[len(home):]
		}
		return path
	}
}

// FindTSInstall looks for TypeScript manifest records, node hook commands, the checkout and
// the wrappers. It only reads; a manifest that cannot be loaded counts as no records.
func FindTSInstall(p paths.Paths) TSInstall {
	var t TSInstall
	if m, err := manifest.Load(p.StatePaths().Manifest); err == nil {
		for _, r := range m.Records {
			if r.Version != nil && version.IsTSEra(*r.Version) {
				t.TSRecords++
			}
			if runsNode(r) {
				t.NodeHooks++
			}
		}
	}
	t.Checkout, t.Wrappers = findCheckout(p)
	return t
}

func runsNode(r *manifest.Record) bool {
	switch r.Kind {
	case manifest.KindJSONHook:
		return r.Command != nil && isNodeCommand(*r.Command)
	case manifest.KindJSONSet:
		if !slices.Equal(r.Pointer, []string{"statusLine"}) || r.Value == nil {
			return false
		}
		c, ok := r.Value.Get("command")
		return ok && c.Kind == jsonc.String && isNodeCommand(c.Str)
	}
	return false
}

func isNodeCommand(cmd string) bool {
	if strings.Contains(cmd, ".mjs") {
		return true
	}
	fields := strings.Fields(cmd)
	if len(fields) == 0 {
		return false
	}
	return fields[0] == "node" || strings.HasSuffix(fields[0], "/node")
}

var wrapperNames = []string{"agent-config", "model-ladder", "agi"}

func isRegular(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func findCheckout(p paths.Paths) (string, []string) {
	var queue []string
	for _, d := range filepath.SplitList(p.Var("PATH")) {
		if d != "" && filepath.IsAbs(d) {
			queue = append(queue, d)
		}
	}
	home := p.Home()
	if home != "" {
		queue = append(queue, filepath.Join(home, ".local", "bin"))
	}
	var checkout string
	var wrappers []string
	seen := map[string]bool{}
	for i := 0; i < len(queue); i++ {
		dir := queue[i]
		if seen[dir] {
			continue
		}
		seen[dir] = true
		for _, name := range wrapperNames {
			path := filepath.Join(dir, name)
			agentHome, binDir, ok := readWrapper(path)
			if !ok {
				continue
			}
			if !slices.Contains(wrappers, path) {
				wrappers = append(wrappers, path)
			}
			if checkout == "" && agentHome != "" && isRegular(filepath.Join(agentHome, "dist", "cli.mjs")) {
				checkout = agentHome
			}
			if binDir != "" {
				queue = append(queue, binDir)
			}
		}
	}
	if checkout == "" && home != "" {
		def := filepath.Join(home, ".local", "share", "agent-config")
		if isRegular(filepath.Join(def, "dist", "cli.mjs")) {
			checkout = def
		}
	}
	sort.Strings(wrappers)
	return checkout, wrappers
}

// IsWrapper reports whether path is a TypeScript wrapper as FindTSInstall recognizes it,
// following a symlink (the agi link) to the script it points at.
func IsWrapper(path string) bool {
	_, ok := WrapperHome(path)
	return ok
}

// WrapperHome reads a TypeScript wrapper as IsWrapper does and returns the checkout it runs,
// its exported AGENT_CONFIG_HOME ("" when missing or relative).
func WrapperHome(path string) (home string, ok bool) {
	home, _, ok = readWrapper(path)
	return home, ok
}

// readWrapper parses a TypeScript wrapper script, returning its home and bin directories
// (empty when missing or relative).
func readWrapper(path string) (home, binDir string, ok bool) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxWrapperSize {
		return "", "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	text := string(data)
	if !strings.HasPrefix(text, "#!/bin/sh") || !strings.Contains(text, "export AGENT_CONFIG_HOME=") || !strings.Contains(text, "dist/cli.mjs") {
		return "", "", false
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if v, found := strings.CutPrefix(line, "export AGENT_CONFIG_HOME="); found {
			home = wrapperPath(unquote(v))
		} else if v, found := strings.CutPrefix(line, "export AGENT_CONFIG_BIN_DIR="); found {
			binDir = wrapperPath(unquote(v))
		}
	}
	if !filepath.IsAbs(home) {
		home = ""
	}
	if !filepath.IsAbs(binDir) {
		binDir = ""
	}
	return home, binDir, true
}

// unquote reads one POSIX shell word made of '...' segments, backslash escapes and bare
// characters, stopping at unquoted whitespace.
func unquote(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				b.WriteString(s[i+1:])
				return b.String()
			}
			b.WriteString(s[i+1 : i+1+j])
			i += j + 1
		case '\\':
			if i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			}
		case ' ', '\t':
			return b.String()
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
