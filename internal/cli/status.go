package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

func newStatusCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "list what agent-config installed and whether it changed",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			asJSON, err := jsonFlag(cmd)
			if err != nil {
				return err
			}
			a := newApp(cmd)
			entries, err := a.Status()
			if err != nil {
				return err
			}
			text := "Nothing installed."
			if len(entries) > 0 {
				lines := make([]string, 0, len(entries))
				for _, e := range entries {
					lines = append(lines, fmt.Sprintf("%-8s %-9s %s  %s",
						e.State, e.Record.Runtime, e.Record.Label, a.Tildify(e.Record.Path)))
				}
				text = strings.Join(lines, "\n")
			}
			list := []*jsonc.Value{}
			for _, e := range entries {
				v := e.Record.JSON()
				v.Members = append(v.Members, jsonc.Member{Key: "state", Value: jsonc.NewString(string(e.State))})
				list = append(list, v)
			}
			data := jsonc.NewObject(jsonc.Member{Key: "entries", Value: jsonc.NewArray(list...)})
			return writeOut(cmd.OutOrStdout(), asJSON, data, text)
		},
	}
	addJSONFlag(cmd)
	return cmd
}
