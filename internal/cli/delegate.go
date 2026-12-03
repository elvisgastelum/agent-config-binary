package cli

import "github.com/spf13/cobra"

func newDelegateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delegate <role> <task|->",
		Short: "run a ladder agent headlessly and print only its reply",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("delegate")
		},
	}
}
