package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

func newDoctorCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "check runtimes and prerequisites",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			asJSON, err := jsonFlag(cmd)
			if err != nil {
				return err
			}
			// Unlike the TypeScript CLI there is no "node" line: agi needs no Node runtime.
			checks, err := newApp(cmd).Doctor()
			if err != nil {
				return err
			}
			lines := make([]string, 0, len(checks))
			list := []*jsonc.Value{}
			for _, c := range checks {
				mark := "warn"
				if c.OK {
					mark = "ok  "
				}
				lines = append(lines, fmt.Sprintf("%s %-18s %s", mark, c.Name, c.Detail))
				list = append(list, jsonc.NewObject(
					jsonc.Member{Key: "name", Value: jsonc.NewString(c.Name)},
					jsonc.Member{Key: "ok", Value: jsonc.NewBool(c.OK)},
					jsonc.Member{Key: "detail", Value: jsonc.NewString(c.Detail)},
				))
			}
			data := jsonc.NewObject(jsonc.Member{Key: "checks", Value: jsonc.NewArray(list...)})
			return writeOut(cmd.OutOrStdout(), asJSON, data, strings.Join(lines, "\n"))
		},
	}
	useGlobalFlags(cmd)
	return cmd
}
