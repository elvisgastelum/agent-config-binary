package cli

import "github.com/spf13/cobra"

func newSelfUpdateCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "self-update",
		Aliases: []string{"update", "u"},
		Short:   "update agent-config itself",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("self-update")
		},
	}
}
