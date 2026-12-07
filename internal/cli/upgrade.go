package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/handoff/upgrade"
)

// finishUpgradeCommand is the command name detect.FinishCommand tells users to run.
const finishUpgradeCommand = "finish-upgrade"

func newFinishUpgradeCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   finishUpgradeCommand,
		Short: "take over a TypeScript agent-config 0.26 install",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r := newRunner(cmd)
			v := newFlagValues(cmd)
			r.app = newApp(cmd)
			return r.finishUpgrade(v, upgrade.Options{})
		},
	}
	useGlobalFlags(cmd)
	return cmd
}

// finishUpgrade plans the take-over, prints it, asks unless --yes, then runs it. Outside a
// terminal it refuses without --yes; --dry-run only prints the plan.
func (r *runner) finishUpgrade(v flagValues, o upgrade.Options) error {
	if v.flag("json") {
		return usageErrorf("--json does not apply to %s", finishUpgradeCommand)
	}
	plan, err := upgrade.NewPlan(r.app, o)
	if err != nil {
		return err
	}
	if plan.Empty() {
		r.output(false, nil, "Nothing to take over: no TypeScript agent-config install was found.")
		return nil
	}
	r.output(false, nil, "Finish upgrade from TypeScript agent-config:\n  "+strings.Join(plan.Lines(), "\n  "))
	if v.flag("dry-run") {
		r.output(false, nil, "\n(dry run)")
		return nil
	}
	if !v.flag("yes") {
		if !r.stdinTTY {
			r.errorf("error: refusing to finish the upgrade without --yes outside a terminal.\n")
			return exitPrinted(ExitUsage)
		}
		if !r.confirm(plan.Confirmation()) {
			return exitPrinted(ExitCancelled)
		}
	}
	res := upgrade.Execute(plan, o)
	return r.reportUpgrade(res)
}

func (r *runner) reportUpgrade(res upgrade.Result) error {
	rep := res.Report(r.app.Tildify)
	out := rep.Out
	restart := ""
	if !rep.Failed {
		out, restart = out[:len(out)-1], out[len(out)-1]
	}
	if len(out) > 0 {
		r.output(false, nil, strings.Join(out, "\n"))
	}
	for _, e := range rep.Err {
		r.errorf("%s\n", e)
	}
	if rep.Failed {
		return exitPrinted(ExitFailure)
	}
	r.output(false, nil, restart)
	return nil
}
