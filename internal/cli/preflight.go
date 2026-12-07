package cli

import (
	"slices"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/spf13/cobra"
)

// notForDelegateFlags are the flags delegate refuses (NOT_FOR_DELEGATE of cli.ts).
func notForDelegateFlags() []string {
	out := slices.Clone(app.CatalogOnlyFlags())
	out = append(out, fixOnlyFlags...)
	out = append(out, ladderOnlyFlags...)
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
		}
	default:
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
// legacy layout migration and the flag refusals, in the order of main() in cli.ts.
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
	withApp(cmd, newApp(cmd))
	if err := refuseMisplaced(v, command); err != nil {
		return err
	}
	itemID := ""
	if (command == "install" || command == "uninstall") && len(args) > 0 {
		itemID = args[0]
	}
	return refuseCatalogFlags(v, itemID, command == "uninstall")
}

// noPreflight keeps the preflight off the commands that parse their own arguments.
func noPreflight(*cobra.Command, []string) error { return nil }
