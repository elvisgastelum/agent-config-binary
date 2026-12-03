package cli

import "github.com/spf13/cobra"

func newFixClaudeCodeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "fix-claude-code",
		Short: "diagnose and repair a Claude Code binary that macOS blocks",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return notImplemented("fix-claude-code")
		},
	}
}
