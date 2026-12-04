package cli

import "github.com/spf13/cobra"

// newHookCommand is the entry point the installed hooks run. No hook is ported yet, so every
// name fails closed: Claude Code treats exit 2 from a PreToolUse hook as a block.
func newHookCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "hook <name>",
		Short: "run an agent runtime hook",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usageErrorf("agi hook needs a hook name, e.g. read-guard")
			}
			_, _ = cmd.ErrOrStderr().Write([]byte("error: agi hook " + args[0] + " is not available in this build yet\n"))
			return exitPrinted(ExitUsage)
		},
	}
}
