package cli

import (
	"math"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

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
			if v.has("timeout") && !positiveNumber(v.str("timeout")) {
				return usageErrorf("--timeout expects a positive number of seconds")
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
				return notImplemented("fix-claude-code")
			case "remote":
				rest := args[1:]
				if len(rest) == 0 {
					return usageErrorf("remote needs a host (an ssh alias or user@host)")
				}
				mode := "diagnose"
				if len(rest) > 1 {
					mode = rest[1]
				}
				if (mode != "diagnose" && mode != "fix") || len(rest) > 2 {
					return usageErrorf("remote <host> takes diagnose or fix")
				}
				return notImplemented("fix-claude-code")
			}
			if len(args) == 0 && len(v.given) == 0 {
				if isTerminal(cmd.InOrStdin()) && isTerminal(cmd.OutOrStdout()) {
					return notImplemented("fix-claude-code")
				}
				return usageErrorf("no terminal for the picker; pass diagnose, fix or remote <host> to fix-claude-code")
			}
			return usageErrorf("fix-claude-code expects diagnose, fix or remote <host>")
		},
	}
	useGlobalFlags(cmd)
	return cmd
}

// positiveNumber reports whether JavaScript's Number(raw) is greater than zero.
func positiveNumber(raw string) bool {
	s := strings.Trim(raw, jsSpace)
	switch {
	case s == "":
		return false
	case s == "Infinity" || s == "+Infinity":
		return true
	case radixRe.MatchString(s):
		base := map[byte]int{'x': 16, 'o': 8, 'b': 2}[s[1]|0x20]
		u, err := strconv.ParseUint(s[2:], base, 64)
		return err != nil || u > 0
	case !numberRe.MatchString(s):
		return false
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f > 0 && !math.IsNaN(f)
}
