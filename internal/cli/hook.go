package cli

import "github.com/spf13/cobra"

func newHookCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "hook",
		Short: "run an agent runtime hook",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("hook")
		},
	}
}
