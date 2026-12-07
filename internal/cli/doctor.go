package cli

import (
	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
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
			list := []*jsonc.Value{}
			for _, c := range checks {
				list = append(list, jsonc.NewObject(
					jsonc.Member{Key: "name", Value: jsonc.NewString(c.Name)},
					jsonc.Member{Key: "ok", Value: jsonc.NewBool(c.OK)},
					jsonc.Member{Key: "detail", Value: jsonc.NewString(c.Detail)},
				))
			}
			data := jsonc.NewObject(jsonc.Member{Key: "checks", Value: jsonc.NewArray(list...)})
			if err := writeOut(cmd.OutOrStdout(), asJSON, data, app.DoctorText(checks)); err != nil {
				return err
			}
			// A TypeScript install not taken over fails doctor, in text and --json alike.
			for _, c := range checks {
				if c.Name == detect.CheckName && !c.OK {
					return exitPrinted(ExitFailure)
				}
			}
			return nil
		},
	}
	useGlobalFlags(cmd)
	return cmd
}
