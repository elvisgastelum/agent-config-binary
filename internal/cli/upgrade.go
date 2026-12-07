package cli

import (
	"fmt"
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
	tildify := r.app.Tildify
	if res.Err != nil {
		r.errorf("error: finish-upgrade failed: %v\n", res.Err)
		if res.RolledBack && res.RestoreErr == nil {
			r.errorf("Nothing was changed: every file is back as it was, and the TypeScript install still works.\n")
		}
		if res.RestoreErr != nil {
			r.errorf("error: could not put everything back: %v\n", res.RestoreErr)
			if res.BackupDir != "" {
				r.errorf("The manifest and configuration from before the run are in %s.\n", tildify(res.BackupDir))
			}
		}
		return exitPrinted(ExitFailure)
	}
	var lines []string
	for _, f := range res.Formatted {
		lines = append(lines, "rewrote "+f)
	}
	for _, f := range res.Forgot {
		lines = append(lines, "forgot  "+tildify(f)+" (folder is gone)")
	}
	lines = append(lines, fmt.Sprintf("Applied %d change(s).", len(res.Applied)))
	for _, p := range res.Projects {
		lines = append(lines, "changed "+tildify(p)+" (commit its agent-config files)")
	}
	for _, k := range res.Kept {
		lines = append(lines, "kept    "+tildify(k)+" (you changed it since install; `agi install` updates it and backs up your copy)")
	}
	for _, n := range res.Notes {
		lines = append(lines, "note: "+n)
	}
	if res.BackupDir != "" {
		lines = append(lines, "The manifest and configuration from before the take-over are kept in "+tildify(res.BackupDir)+".")
	}
	for _, p := range res.Checkout.Removed {
		lines = append(lines, "removed "+tildify(p))
	}
	r.output(false, nil, strings.Join(lines, "\n"))
	failed := false
	if res.CheckoutErr != nil {
		r.errorf("error: the TypeScript checkout and wrappers were left: %v\n", res.CheckoutErr)
		failed = true
	}
	for _, f := range res.Checkout.Failed {
		r.errorf("error: could not remove %s: %v\n", tildify(f.Path), f.Err)
		failed = true
	}
	if cmds := res.Checkout.Commands(); len(cmds) > 0 {
		r.errorf("Run these to finish:\n  %s\n", strings.Join(cmds, "\n  "))
	}
	if failed {
		return exitPrinted(ExitFailure)
	}
	r.output(false, nil, "Restart running agent sessions to load the agi hooks.")
	return nil
}
