package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/startup"
	"github.com/spf13/cobra"
)

// notForDelegateFlags are the flags delegate refuses (NOT_FOR_DELEGATE of cli.ts).
func notForDelegateFlags() []string {
	out := slices.Clone(app.CatalogOnlyFlags())
	out = append(out, fixOnlyFlags...)
	out = append(out, ladderOnlyFlags...)
	out = append(out, updateOnlyFlags...)
	return append(out, "yes", "dry-run", "force")
}

// refuseMisplaced refuses flags that belong to another command, as main() of cli.ts does.
// command is the canonical command name, empty for the root.
func refuseMisplaced(v flagValues, command string) error {
	switch command {
	case "delegate":
		if g, ok := v.firstGiven(notForDelegateFlags()...); ok {
			return usageErrorf("--%s does not apply to delegate", g)
		}
	case "fix-claude-code":
		for _, g := range v.given {
			if slices.Contains(delegateOnlyFlags, g) && g != "timeout" {
				return usageErrorf("--%s only applies to delegate", g)
			}
			if slices.Contains(updateOnlyFlags, g) {
				return usageErrorf("--%s only applies to self-update", g)
			}
		}
	default:
		if command != "self-update" {
			if g, ok := v.firstGiven(updateOnlyFlags...); ok {
				return usageErrorf("--%s only applies to self-update", g)
			}
		}
		if g, ok := v.firstGiven(append(slices.Clone(delegateOnlyFlags), fixOnlyFlags...)...); ok {
			if slices.Contains(fixOnlyFlags, g) {
				return usageErrorf("--%s only applies to fix-claude-code", g)
			}
			return usageErrorf("--%s only applies to delegate", g)
		}
	}
	return nil
}

// preflight runs before every command that uses the global flags: the version answer, the
// start-up check (refuse a layout older than 0.26, notice a TypeScript install not taken over),
// the legacy layout migration and the flag refusals, in the order of main() in cli.ts. The
// start-up check runs before newApp so a refused layout is left untouched. Last, after the
// flag refusals, it re-applies the saved configuration once after a package-manager upgrade
// (startup.Reapply) unless the command is delegate, the help stand-in or finish-upgrade, or
// --dry-run is given. A failed re-apply only warns on stderr; the command still runs.
func preflight(cmd *cobra.Command, args []string) error {
	v := newFlagValues(cmd)
	if v.flag("version") {
		printVersion(cmd.OutOrStdout(), v.flag("json"))
		return exitPrinted(ExitOK)
	}
	command := ""
	if cmd.HasParent() {
		command = cmd.Name()
	}
	// finish-upgrade is what the notice asks for, so it does not repeat it.
	notice := cmd.ErrOrStderr()
	if command == finishUpgradeCommand {
		notice = io.Discard
	}
	if err := startup.Check(paths.FromOS(), notice); err != nil {
		var refused *startup.RefusedError
		if errors.As(err, &refused) {
			_, _ = io.WriteString(cmd.ErrOrStderr(), refused.Message)
			return exitPrinted(ExitFailure)
		}
		return err
	}
	withApp(cmd, newApp(cmd))
	if err := refuseMisplaced(v, command); err != nil {
		return err
	}
	itemID := ""
	if (command == "install" || command == "uninstall") && len(args) > 0 {
		itemID = args[0]
	}
	if err := refuseCatalogFlags(v, itemID, command == "uninstall"); err != nil {
		return err
	}
	if skipsReapply(v, command, args) {
		return nil
	}
	if err := startup.Reapply(newApp(cmd), cmd.ErrOrStderr()); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "agent-config: warning: start-up re-apply failed: %v; it runs again on the next start\n", err)
	}
	return nil
}

// helpStandIn is the name of the hidden command that stands in for cobra's help command.
const helpStandIn = "no-help"

// skipsReapply reports whether the command runs without the start-up re-apply: delegate,
// finish-upgrade (it does the take-over itself), a dry run (which promises no writes) and an
// unknown command. `agi help` reaches the preflight as the root command (cmd.Name() "agi",
// command "") with args ["help"], and the root answers any argument as an unknown command,
// so a root with arguments is skipped; the help stand-in is skipped too.
func skipsReapply(v flagValues, command string, args []string) bool {
	switch command {
	case "delegate", helpStandIn, finishUpgradeCommand:
		return true
	case "":
		if len(args) > 0 {
			return true
		}
	}
	return v.flag("dry-run")
}

// noPreflight keeps the preflight off the commands that parse their own arguments.
func noPreflight(*cobra.Command, []string) error { return nil }
