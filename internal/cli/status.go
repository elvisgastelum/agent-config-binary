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
		Args:  cobra.ArbitraryArgs,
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
				// Like TS {...record, state}: a state member the record kept is overwritten in place.
				state := jsonc.NewString(string(e.State))
				replaced := false
				for i := range v.Members {
					if v.Members[i].Key == "state" {
						v.Members[i].Value = state
						replaced = true
					}
				}
				if !replaced {
					v.Members = append(v.Members, jsonc.Member{Key: "state", Value: state})
				}
				list = append(list, v)
			}
			data := jsonc.NewObject(jsonc.Member{Key: "entries", Value: jsonc.NewArray(list...)})
			return writeOut(cmd.OutOrStdout(), asJSON, data, text)
		},
	}
	useGlobalFlags(cmd)
	return cmd
}
