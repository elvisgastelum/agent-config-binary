package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

func newConfigCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "print the saved configuration and its path",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			asJSON, err := jsonFlag(cmd)
			if err != nil {
				return err
			}
			a := newApp(cmd)
			cfg, err := a.LoadConfig()
			if err != nil {
				return err
			}
			path := a.Paths().ConfigPath()
			body := string(cfg.Marshal())
			parsed, err := jsonc.ParseJSON("config", body)
			if err != nil {
				return err
			}
			data := jsonc.NewObject(
				jsonc.Member{Key: "path", Value: jsonc.NewString(path)},
				jsonc.Member{Key: "config", Value: parsed},
			)
			return writeOut(cmd.OutOrStdout(), asJSON, data, path+"\n"+strings.TrimSuffix(body, "\n"))
		},
	}
	useGlobalFlags(cmd)
	return cmd
}
