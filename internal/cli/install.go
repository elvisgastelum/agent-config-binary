package cli

import "github.com/spf13/cobra"

func newInstallCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "install [item]",
		Aliases: []string{"apply", "i"},
		Short:   "re-apply the saved catalog items",
		Args:    cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("install")
		},
	}
}
