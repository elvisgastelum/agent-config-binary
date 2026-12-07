package macfix

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// RemoteOptions configures RunRemote.
type RemoteOptions struct {
	Host   string
	Mode   Mode
	Binary string
	// LaunchTimeoutSec is forwarded as --timeout when set.
	LaunchTimeoutSec *float64
	// Password is sent over ssh's stdin, and only in fix mode.
	Password *string
}

// SSH runs ssh. Tests replace it to see every argument and byte of stdin.
type SSH interface {
	// Probe runs ssh with stdin closed, stdout captured and stderr discarded. An error means
	// ssh could not start.
	Probe(args []string) (RunResult, error)
	// Exec runs ssh with input (nil for none) on stdin and its stdout and stderr passed through.
	Exec(args []string, input *string) (RunResult, error)
}

// ShellQuote single-quotes value for a POSIX shell.
func ShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

var safeHostRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:%-]*$`)

// IsSafeHost reports whether host is an ssh alias or user@host. Anything starting with '-'
// would be parsed as an ssh option.
func IsSafeHost(host string) bool { return safeHostRe.MatchString(host) }

// Launcher is the shell code that sets L to the agent-config on the remote Mac: a TypeScript
// install at ${AGENT_CONFIG_BIN_DIR:-$HOME/.local/bin}/agent-config comes first, then agent-config
// or agi on the remote PATH widened with Homebrew's /opt/homebrew/bin and /usr/local/bin, which a
// non-interactive ssh shell lacks. The password is never part of it: the remote reads it from
// stdin.
const Launcher = `L="${AGENT_CONFIG_BIN_DIR:-$HOME/.local/bin}/agent-config"; ` +
	`[ -x "$L" ] || L="$(PATH="${AGENT_CONFIG_BIN_DIR:-$HOME/.local/bin}:$PATH:/opt/homebrew/bin:/usr/local/bin"; ` +
	`command -v agent-config || command -v agi)" || L=agent-config; "$L"`

// RemoteCommand is the command run on the remote Mac. Its arguments are the ones the
// TypeScript CLI sends, so either CLI can run it.
func RemoteCommand(mode Mode, binary string, launchTimeoutSec *float64, stdinPassword bool) string {
	parts := []string{Launcher, FixCommand, string(mode)}
	if binary != "" {
		parts = append(parts, "--binary", ShellQuote(binary))
	}
	if launchTimeoutSec != nil {
		parts = append(parts, "--timeout", FormatNumber(*launchTimeoutSec))
	}
	if stdinPassword {
		parts = append(parts, "--password-stdin")
	}
	return strings.Join(parts, " ")
}

const jsWS = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

var (
	sshHostRe  = regexp.MustCompile(`^` + jsWS + `*[Hh][Oo][Ss][Tt]` + jsWS + `*(?:=|` + jsWS + `)` + jsWS + `*([^\n\r\x{2028}\x{2029}]+?)` + jsWS + `*$`)
	jsWSRunRe  = regexp.MustCompile(jsWS + `+`)
	patternsRe = regexp.MustCompile(`[*?!]`)
)

// SSHHostsFrom lists the concrete host aliases an ssh config names, in file order and without
// duplicates. Wildcard and negated patterns (*, ?, !) name no single machine and are skipped;
// Include files are not followed.
func SSHHostsFrom(config string) []string {
	hosts := []string{}
	for _, line := range strings.Split(config, "\n") {
		m := sshHostRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		for _, alias := range jsWSRunRe.Split(m[1], -1) {
			if !patternsRe.MatchString(alias) && IsSafeHost(alias) && !slices.Contains(hosts, alias) {
				hosts = append(hosts, alias)
			}
		}
	}
	return hosts
}

// SSHHosts lists the host aliases in ~/.ssh/config; none when it is missing or unreadable.
func SSHHosts(home string) []string {
	data, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		return []string{}
	}
	return SSHHostsFrom(string(data))
}

// SSHArgs runs command on host non-interactively, ending option parsing before the host.
func SSHArgs(host, command string) []string {
	return []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "--", host, command}
}

// MinRemoteVersion is the first agent-config version with fix-claude-code and its password flags.
const MinRemoteVersion = "0.23.0"

// remoteVersionRe accepts the bare version both CLIs print: x.y.z, with a pre-release such as
// Go's 0.30.0-dev, and build metadata.
var remoteVersionRe = regexp.MustCompile(`^\d+\.\d+\.\d+(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// VersionAtLeast reports whether version a is at least b, both as x.y.z with an optional
// semver pre-release, which orders before its release (0.23.0-rc.1 < 0.23.0).
func VersionAtLeast(a, b string) bool {
	ca, pa := splitVersion(a)
	cb, pb := splitVersion(b)
	for i := range 3 {
		x, y := part(ca, i), part(cb, i)
		if x != y {
			return x > y
		}
	}
	return comparePrerelease(pa, pb) >= 0
}

func splitVersion(v string) ([]string, string) {
	v, _, _ = strings.Cut(v, "+")
	core, pre, _ := strings.Cut(v, "-")
	return strings.Split(core, "."), pre
}

// part is the i-th numeric part, zero when missing or not a number, like a missing part in TS.
func part(parts []string, i int) uint64 {
	if i >= len(parts) {
		return 0
	}
	n, _ := strconv.ParseUint(parts[i], 10, 64)
	return n
}

// comparePrerelease orders pre-releases by semver 2.0 rule 11; no pre-release is the highest.
func comparePrerelease(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	ia, ib := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(ia) && i < len(ib); i++ {
		na, ea := strconv.ParseUint(ia[i], 10, 64)
		nb, eb := strconv.ParseUint(ib[i], 10, 64)
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		case ea == nil:
			return -1
		case eb == nil:
			return 1
		default:
			if c := strings.Compare(ia[i], ib[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(ia) < len(ib):
		return -1
	case len(ia) > len(ib):
		return 1
	}
	return 0
}

// RemoteVersionProblem says what to tell the user when the agent-config on the other Mac cannot
// run this command, or "" when it can. output is what its --version printed there.
func RemoteVersionProblem(host string, status *int, output string) string {
	const fix = "update it there (agent-config self-update, or re-run its install.sh), then retry"
	if status != nil && *status == 255 {
		return fmt.Sprintf("could not reach %s over ssh (key-based login is required)", host)
	}
	version := jsTrim(output)
	if status == nil || *status != 0 || !remoteVersionRe.MatchString(version) {
		return fmt.Sprintf("agent-config does not run on %s: install it there first (its install.sh)", host)
	}
	if !VersionAtLeast(version, MinRemoteVersion) {
		return fmt.Sprintf("agent-config %s on %s is older than %s, which added %s: %s", version, host, MinRemoteVersion, FixCommand, fix)
	}
	return ""
}

// RunRemote runs the fix on another Mac over ssh and returns the remote exit code (255 when
// ssh itself fails). The password, in fix mode only, goes over ssh's stdin.
func RunRemote(ssh SSH, o RemoteOptions) (int, error) {
	if !IsSafeHost(o.Host) {
		return 0, fmt.Errorf("invalid host '%s'", o.Host)
	}
	probe, err := ssh.Probe(SSHArgs(o.Host, Launcher+" --version"))
	if err != nil {
		return 0, err
	}
	if problem := RemoteVersionProblem(o.Host, probe.Status, probe.Stdout); problem != "" {
		return 0, fmt.Errorf("%s", problem)
	}
	stdinPassword := o.Mode == ModeFix && o.Password != nil
	var input *string
	if stdinPassword {
		in := *o.Password + "\n"
		input = &in
	}
	r, err := ssh.Exec(SSHArgs(o.Host, RemoteCommand(o.Mode, o.Binary, o.LaunchTimeoutSec, stdinPassword)), input)
	if err != nil {
		return 0, err
	}
	if r.Status == nil {
		return 255, nil
	}
	return *r.Status, nil
}
