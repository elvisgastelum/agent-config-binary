package cli

import (
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/macfix"
	"github.com/elvisgastelum/agent-config/internal/paths"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	tuimacfix "github.com/elvisgastelum/agent-config/internal/tui/macfix"
)

// The fixer's side effects, replaced by tests: no test runs codesign, sudo or ssh for real.
var (
	fixSystem    = func() macfix.System { return macfix.RealSystem{Paths: paths.FromOS()} }
	fixSupported = macfix.Supported
	fixSSH       = func(stdout, stderr io.Writer) macfix.SSH { return macfix.RealSSH{Stdout: stdout, Stderr: stderr} }
	fixPrompt    = macfix.PromptHidden
	// fixTerminal reports whether stdin and stdout are a terminal, for the picker.
	fixTerminal = func(cmd *cobra.Command) bool {
		return isTerminal(cmd.InOrStdin()) && isTerminal(cmd.OutOrStdout())
	}
)

// fixDeps is the TUI fix flow over the same side effects as the subcommands.
func fixDeps(a *app.App) tuimacfix.Deps {
	home := a.Paths().Home()
	return tuimacfix.Deps{
		System:       fixSystem,
		Supported:    fixSupported,
		SSH:          fixSSH,
		Hosts:        func() []string { return macfix.SSHHosts(home) },
		PasswordFile: macfix.PasswordFromFile,
	}
}

// runFixTUI opens the full-screen app straight on the fix flow, without the main menu, like
// runFixTui in TS src/tui.ts: which Mac, diagnose or fix, and the password in a masked reader.
var runFixTUI = func(cmd *cobra.Command) error {
	a := newApp(cmd)
	code, err := tuiapp.Run(tuiapp.Options{
		App:    a,
		Getenv: a.Paths().Var,
		In:     cmd.InOrStdin(),
		Out:    cmd.OutOrStdout(),
		Stdout: cmd.OutOrStdout(),
		Start: func(env *tuiapp.Env) tuiapp.Flow {
			return tuimacfix.New(env, fixDeps(a), true)
		},
	})
	if err != nil {
		return err
	}
	return exitWith(code)
}

// plainReporter prints the fixer's progress like plainReporter in cli.ts.
type plainReporter struct{ w io.Writer }

func (r plainReporter) Section(t string) { _, _ = fmt.Fprintln(r.w, t) }
func (r plainReporter) OK(t string)      { _, _ = fmt.Fprintf(r.w, "  ok   %s\n", t) }
func (r plainReporter) Fail(t string)    { _, _ = fmt.Fprintf(r.w, "  FAIL %s\n", t) }
func (r plainReporter) Info(t string)    { _, _ = fmt.Fprintf(r.w, "  ..   %s\n", t) }

// exitWith ends the command with code and nothing more printed.
func exitWith(code int) error {
	if code == ExitOK {
		return nil
	}
	return exitPrinted(code)
}

func newFixClaudeCodeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "fix-claude-code",
		Short: "diagnose and repair a Claude Code binary that macOS blocks",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			v := newFlagValues(cmd)
			if v.flag("json") {
				return usageErrorf("--json does not apply to fix-claude-code")
			}
			if g, ok := v.firstGiven("yes", "dry-run", "force", "runtime"); ok {
				return usageErrorf("--%s does not apply to fix-claude-code", g)
			}
			if v.flag("password-stdin") && v.str("password-file") != "" {
				return usageErrorf("use either --password-stdin or --password-file, not both")
			}
			var timeoutSec *float64
			if v.has("timeout") {
				n := jsNumber(v.str("timeout"))
				if !(n > 0) {
					return usageErrorf("--timeout expects a positive number of seconds")
				}
				timeoutSec = &n
			}
			// resolvePassword reads the admin password for fix only, never for diagnose.
			resolvePassword := func(mode macfix.Mode, canPrompt bool) (*string, error) {
				if mode != macfix.ModeFix {
					return nil, nil
				}
				var pw string
				var err error
				switch {
				case v.str("password-file") != "":
					pw, err = macfix.PasswordFromFile(v.str("password-file"))
				case v.flag("password-stdin"):
					pw, err = macfix.PasswordFromStdin(cmd.InOrStdin())
				case canPrompt:
					pw, err = fixPrompt("Admin password: ", cmd.InOrStdin(), cmd.ErrOrStderr())
				default:
					return nil, nil
				}
				if errors.Is(err, macfix.ErrCancelled) {
					return nil, exitPrinted(ExitCancelled)
				}
				if err != nil {
					return nil, err
				}
				return &pw, nil
			}
			var target string
			if len(args) > 0 {
				target = args[0]
			}
			switch target {
			case "diagnose", "fix":
				if len(args) > 1 {
					return usageErrorf("unexpected argument %q", args[1])
				}
				say := plainReporter{cmd.OutOrStdout()}
				if !fixSupported {
					say.Fail(macfix.UnsupportedMessage)
					return exitWith(macfix.ExitRefused)
				}
				mode := macfix.Mode(target)
				// Locally the terminal belongs to sudo's own checks, so it never prompts here.
				password, err := resolvePassword(mode, false)
				if err != nil {
					return err
				}
				opts := macfix.Options{Mode: mode, Binary: v.str("binary"), Password: password}
				if timeoutSec != nil {
					opts.LaunchTimeoutMs = *timeoutSec * 1000
				}
				code, err := macfix.RunFix(fixSystem(), opts, say)
				if err != nil {
					return err
				}
				return exitWith(code)
			case "remote":
				rest := args[1:]
				if len(rest) == 0 {
					return usageErrorf("remote needs a host (an ssh alias or user@host)")
				}
				mode := "diagnose"
				if len(rest) > 1 {
					mode = rest[1]
				}
				if !macfix.IsMode(mode) || len(rest) > 2 {
					return usageErrorf("remote <host> takes diagnose or fix")
				}
				password, err := resolvePassword(macfix.Mode(mode), true)
				if err != nil {
					return err
				}
				code, err := macfix.RunRemote(fixSSH(cmd.OutOrStdout(), cmd.ErrOrStderr()), macfix.RemoteOptions{
					Host:             rest[0],
					Mode:             macfix.Mode(mode),
					Binary:           v.str("binary"),
					LaunchTimeoutSec: timeoutSec,
					Password:         password,
				})
				if err != nil {
					return err
				}
				return exitWith(code)
			}
			if len(args) == 0 && len(v.given) == 0 {
				if fixTerminal(cmd) {
					return runFixTUI(cmd)
				}
				return usageErrorf("no terminal for the picker; pass diagnose, fix or remote <host> to fix-claude-code")
			}
			return usageErrorf("fix-claude-code expects diagnose, fix or remote <host>")
		},
	}
	useGlobalFlags(cmd)
	return cmd
}

// jsNumber is JavaScript's Number(raw) for a string: NaN when it is not a number.
func jsNumber(raw string) float64 {
	s := strings.Trim(raw, jsSpace)
	switch {
	case s == "":
		return 0
	case s == "Infinity" || s == "+Infinity":
		return math.Inf(1)
	case s == "-Infinity":
		return math.Inf(-1)
	case radixRe.MatchString(s):
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]|0x20]
		n, ok := new(big.Int).SetString(s[2:], base)
		if !ok {
			return math.NaN()
		}
		f, _ := new(big.Float).SetInt(n).Float64()
		return f
	case !numberRe.MatchString(s):
		return math.NaN()
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return math.NaN()
	}
	return f
}
