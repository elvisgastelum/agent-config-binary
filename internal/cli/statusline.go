package cli

import "github.com/spf13/cobra"

func newStatuslineCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "statusline",
		Short: "print the agent status line",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("statusline")
		},
	}
}
