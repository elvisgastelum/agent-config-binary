package cli

import (
	"github.com/elvisgastelum/agent-config/internal/statusline"
	"github.com/spf13/cobra"
)

// newStatuslineCommand is `agi statusline`: Claude Code's status line command. It reads the
// status line JSON on stdin and prints one line, with no preflight (see NewRootCommand), so
// it never prints notices, writes config or reaches the network.
func newStatuslineCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "statusline",
		Short: "print the agent status line",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return statusline.Run(cmd.InOrStdin(), cmd.OutOrStdout())
		},
	}
}
