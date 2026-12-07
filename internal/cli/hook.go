package cli

import (
	"os"

	"github.com/elvisgastelum/agent-config/internal/hookrun"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/spf13/cobra"
)

// newHookCommand is the entry point the installed hooks run: `agi hook <name>` reads the hook
// JSON on stdin and writes the guard's decision, with no preflight (see NewRootCommand), so it
// never prints notices, writes config or reaches the network. Names with no guard in this
// build fail closed: Claude Code treats exit 2 from a PreToolUse hook as a block.
func newHookCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "hook <name>",
		Short: "run an agent runtime hook",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return usageErrorf("agi hook needs a hook name, e.g. read-guard")
			}
			env := paths.FromOS()
			code := hookrun.Run(args[0], hookrun.Request{
				Stdin:  cmd.InOrStdin(),
				Stdout: cmd.OutOrStdout(),
				Stderr: cmd.ErrOrStderr(),
				Env:    env.Var,
				Getwd:  os.Getwd,
			})
			if code != ExitOK {
				return exitPrinted(code)
			}
			return nil
		},
	}
}
