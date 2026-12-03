package cli

import "github.com/spf13/cobra"

func newUninstallCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall [item]",
		Short: "remove an installed item and restore what it replaced",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("uninstall")
		},
	}
}
