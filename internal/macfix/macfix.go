// Package macfix is the fix-claude-code-permissions item's tool: it unblocks a Claude Code binary
// that macOS refuses to launch (`agent-config fix-claude-code`), on this Mac or on another one
// over ssh. It ports src/macfix.ts of the TypeScript CLI. Every side effect goes through System,
// so the repair sequence is tested with a fake Mac. The admin password only ever travels through
// stdin: never an argument, a log line, a file this tool writes or the saved configuration.
package macfix

import (
	"errors"
	"math"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// AnthropicTeamID is Anthropic PBC's public Apple Developer Team ID. Not a secret: it is in
// every signed build.
const AnthropicTeamID = "Q6L2SF6YDW"

// DefaultLaunchTimeoutMs bounds each launch test unless --timeout says otherwise.
const DefaultLaunchTimeoutMs = 20_000

const syspolicydRestartWait = 4 * time.Second

// FixCommand is the command that runs this tool, as `agent-config fix-claude-code`.
const FixCommand = "fix-claude-code"

// Mode is diagnose (changes nothing) or fix.
type Mode string

// The two modes.
const (
	ModeDiagnose Mode = "diagnose"
	ModeFix      Mode = "fix"
)

// IsMode reports whether v names a mode.
func IsMode(v string) bool { return v == string(ModeDiagnose) || v == string(ModeFix) }

// Exit codes of RunFix.
const (
	ExitHealthy = 0
	ExitFailing = 1
	ExitRefused = 2
)

// ErrCancelled reports that the user cancelled the hidden password prompt.
var ErrCancelled = errors.New("cancelled")

// Options configures RunFix.
type Options struct {
	Mode   Mode
	Binary string
	// LaunchTimeoutMs bounds each launch test; zero means DefaultLaunchTimeoutMs.
	LaunchTimeoutMs float64
	// Password is the admin password for sudo. Without it, sudo runs with -n and fails unless
	// passwordless.
	Password *string
}

// Reporter receives the progress lines of RunFix.
type Reporter interface {
	Section(title string)
	OK(text string)
	Fail(text string)
	Info(text string)
}

// RunResult is what a finished command left behind. Status is nil when the command did not
// exit on its own (killed by a signal, or it could not start), like Node's spawnSync.
type RunResult struct {
	Status   *int
	Stdout   string
	Stderr   string
	TimedOut bool
}

// RunOptions configures one command. Never put a secret in the arguments; pass it as Input.
type RunOptions struct {
	// Input is written to the child's stdin; nil leaves stdin closed (/dev/null).
	Input *string
	// Timeout kills the command after this long; zero means no limit.
	Timeout time.Duration
}

// System is every side effect the fixer needs, so the repair sequence can be tested with a fake.
type System interface {
	Run(cmd string, args []string, opts RunOptions) RunResult
	IsFile(path string) bool
	Realpath(path string) (string, error)
	Home() string
	Env(name string) (string, bool)
	Sleep(d time.Duration)
}

func exited(r RunResult, code int) bool { return r.Status != nil && *r.Status == code }

// ListsQuarantine reports whether xattr's output lists com.apple.quarantine.
func ListsQuarantine(xattrOutput string) bool {
	for _, line := range strings.Split(xattrOutput, "\n") {
		if jsTrim(line) == "com.apple.quarantine" {
			return true
		}
	}
	return false
}

// teamIDRe is /^TeamIdentifier=(.+)$/m: a JavaScript line starts and ends at \n, \r, U+2028 and
// U+2029, and . matches none of them.
var teamIDRe = regexp.MustCompile(`(?:^|[\n\r\x{2028}\x{2029}])TeamIdentifier=([^\n\r\x{2028}\x{2029}]+)(?:[\n\r\x{2028}\x{2029}]|$)`)

// ParseTeamID reads the TeamIdentifier line of `codesign -dv`; ok is false without one.
func ParseTeamID(codesignOutput string) (string, bool) {
	m := teamIDRe.FindStringSubmatch(codesignOutput)
	if m == nil {
		return "", false
	}
	return jsTrim(m[1]), true
}

// SudoInvocation builds sudo's arguments. The password goes through stdin only, so it never
// shows up in a process listing; without one, sudo runs non-interactively.
func SudoInvocation(password *string, command []string) (args []string, input *string) {
	if password == nil {
		return append([]string{"-n"}, command...), nil
	}
	in := *password + "\n"
	return append([]string{"-S", "-p", ""}, command...), &in
}

// FindBinary returns the real path of the claude binary to repair: explicit when given, else
// the first file among the login shell's `command -v claude`, Homebrew and the installer's
// paths. ok is false when none exists.
func FindBinary(sys System, explicit string) (string, bool, error) {
	var candidates []string
	if explicit != "" {
		candidates = append(candidates, explicit)
	} else {
		// A non-interactive SSH shell has a bare PATH; the login shell knows where claude lives.
		shell, ok := sys.Env("SHELL")
		if !ok {
			shell = "zsh"
		}
		login := sys.Run(shell, []string{"-lic", "command -v claude"}, RunOptions{Timeout: 15 * time.Second})
		lines := strings.Split(jsTrim(login.Stdout), "\n")
		if found := lines[len(lines)-1]; found != "" {
			candidates = append(candidates, found)
		}
		if brew, ok := sys.Env("HOMEBREW_PREFIX"); ok && brew != "" {
			candidates = append(candidates, filepath.Join(brew, "bin", "claude"))
		}
		candidates = append(candidates,
			filepath.Join(sys.Home(), ".local", "bin", "claude"),
			filepath.Join(sys.Home(), ".claude", "local", "claude"))
	}
	for _, c := range candidates {
		if sys.IsFile(c) {
			real, err := sys.Realpath(c)
			if err != nil {
				return "", false, err
			}
			return real, true, nil
		}
	}
	return "", false, nil
}

func checkSignature(sys System, bin string, say Reporter) bool {
	if exited(sys.Run("codesign", []string{"--verify", "--strict", bin}, RunOptions{}), 0) {
		say.OK("code signature valid")
	} else {
		say.Fail("code signature invalid")
		return false
	}
	team, ok := ParseTeamID(sys.Run("codesign", []string{"-dv", bin}, RunOptions{}).Stderr)
	if ok && team == AnthropicTeamID {
		say.OK("signed by Anthropic PBC (Team " + team + ")")
	} else {
		if !ok {
			team = "none"
		}
		say.Fail("unexpected Team ID '" + team + "' (want " + AnthropicTeamID + ")")
		return false
	}
	if exited(sys.Run("codesign", []string{"--verify", "-R=notarized", "--check-notarization", bin}, RunOptions{}), 0) {
		say.OK("notarized")
	} else {
		say.Fail("not notarized")
		return false
	}
	return true
}

// msDuration turns JavaScript milliseconds into a timeout; one too long to represent means none.
func msDuration(ms float64) time.Duration {
	d := ms * float64(time.Millisecond)
	if math.IsInf(d, 0) || math.IsNaN(d) || d >= math.MaxInt64 {
		return 0
	}
	return time.Duration(d)
}

func launchTest(sys System, bin string, timeoutMs float64, say Reporter) bool {
	r := sys.Run(bin, []string{"--version"}, RunOptions{Timeout: msDuration(timeoutMs)})
	if exited(r, 0) {
		say.OK("launches: " + jsTrim(r.Stdout))
		return true
	}
	if r.TimedOut {
		say.Fail("launch hung for " + FormatNumber(timeoutMs/1000) + "s and was killed")
	} else {
		status := "null"
		if r.Status != nil {
			status = strconv.Itoa(*r.Status)
		}
		out := r.Stderr
		if out == "" {
			out = r.Stdout
		}
		say.Fail("launch exited " + status + ": " + jsTrim(out))
	}
	return false
}

func syspolicydUptime(sys System) string {
	pid := strings.Split(jsTrim(sys.Run("pgrep", []string{"-x", "syspolicyd"}, RunOptions{}).Stdout), "\n")[0]
	if pid == "" {
		return "not running"
	}
	if up := jsTrim(sys.Run("ps", []string{"-o", "etime=", "-p", pid}, RunOptions{}).Stdout); up != "" {
		return up
	}
	return "unknown"
}

// RunFix diagnoses and, in fix mode, repairs the binary. It returns a process exit code:
// ExitHealthy launches fine, ExitFailing still failing, ExitRefused refused. An error is one
// the TypeScript CLI would throw (a binary that vanished between the checks).
func RunFix(sys System, opts Options, say Reporter) (int, error) {
	timeoutMs := opts.LaunchTimeoutMs
	if timeoutMs == 0 {
		timeoutMs = DefaultLaunchTimeoutMs
	}
	bin, ok, err := FindBinary(sys, opts.Binary)
	if err != nil {
		return ExitFailing, err
	}
	if !ok {
		say.Fail("could not find a claude binary (use --binary PATH)")
		return ExitRefused, nil
	}
	say.Info("binary: " + bin)
	say.Info("syspolicyd uptime: " + syspolicydUptime(sys))

	say.Section("signature")
	if !checkSignature(sys, bin, say) {
		say.Fail("refusing to touch a binary that is not Anthropic-signed and notarized")
		return ExitRefused, nil
	}

	say.Section("quarantine")
	quarantined := ListsQuarantine(sys.Run("xattr", []string{bin}, RunOptions{}).Stdout)
	if quarantined {
		say.Info("com.apple.quarantine is set")
	} else {
		say.OK("not quarantined")
	}

	say.Section("launch")
	if launchTest(sys, bin, timeoutMs, say) {
		return ExitHealthy, nil
	}
	if opts.Mode == ModeDiagnose {
		say.Info("run again with 'fix' to repair")
		return ExitFailing, nil
	}

	say.Section("fix")
	if quarantined {
		if exited(sys.Run("xattr", []string{"-d", "com.apple.quarantine", bin}, RunOptions{}), 0) {
			say.OK("removed quarantine flag")
			if launchTest(sys, bin, timeoutMs, say) {
				return ExitHealthy, nil
			}
		} else {
			say.Fail("could not remove the quarantine flag")
		}
	}

	say.Info("restarting syspolicyd (launchd respawns it)")
	args, input := SudoInvocation(opts.Password, []string{"killall", "syspolicyd"})
	if !exited(sys.Run("sudo", args, RunOptions{Input: input}), 0) {
		say.Fail("sudo failed: wrong password, or none given (use --password-stdin / --password-file, or the TUI)")
		return ExitFailing, nil
	}
	sys.Sleep(syspolicydRestartWait)
	say.OK("syspolicyd restarted")
	if launchTest(sys, bin, timeoutMs, say) {
		return ExitHealthy, nil
	}

	say.Info("still failing: approve it on the machine (System Settings > Privacy & Security > Open Anyway) or reboot")
	return ExitFailing, nil
}

// jsSpace is the set String.prototype.trim removes.
const jsSpace = " \t\n\v\f\r\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

func jsTrim(s string) string { return strings.Trim(s, jsSpace) }

// FormatNumber writes a number the way JavaScript's String(n) does for the values a timeout
// can take.
func FormatNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	if a := math.Abs(f); a >= 1e21 || a < 1e-6 {
		s := strconv.FormatFloat(f, 'e', -1, 64)
		// Go writes 1e-07 where JavaScript writes 1e-7.
		mant, exp, _ := strings.Cut(s, "e")
		digits := strings.TrimLeft(exp[1:], "0")
		if digits == "" {
			digits = "0"
		}
		return mant + "e" + exp[:1] + digits
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// UnsupportedMessage is what diagnose and fix report on a system other than macOS, which they
// refuse with ExitRefused before running anything; remote <host> still works from there.
const UnsupportedMessage = "fix-claude-code repairs macOS only: this system is not a Mac (use remote <host> to fix another Mac)"
