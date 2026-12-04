package cli

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func newDelegateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delegate <role> <task|->",
		Short: "run a ladder agent headlessly and print only its reply",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Like DELEGATED_ENV and LEGACY_DELEGATED_ENV of delegate.ts; internal/paths reads the env.
			if p := paths.FromOS(); p.Setting("DELEGATED") != "" || slices.Contains(p.LegacySettings(), "MODEL_LADDER_DELEGATED") {
				_, _ = cmd.ErrOrStderr().Write([]byte("error: agent-config delegate cannot run inside an agent it started (no nested delegation).\n" +
					"  fix: answer with what you have, or reply STATUS: escalate so the caller climbs a rung.\n"))
				return exitPrinted(ExitNested)
			}
			v := newFlagValues(cmd)
			if len(args) == 0 || !tiers.IsRole(args[0]) {
				roles := make([]string, len(tiers.Roles))
				for i, r := range tiers.Roles {
					roles[i] = string(r)
				}
				return usageErrorf("delegate expects one of %s", strings.Join(roles, ", "))
			}
			role := args[0]
			tier := "fast"
			if v.has("tier") {
				tier = v.str("tier")
			}
			if !tiers.IsTier(tier) {
				return usageErrorf("unknown tier %q", tier)
			}
			if v.has("verify") {
				verify := strings.Trim(v.str("verify"), jsSpace)
				if role != string(tiers.RoleEdit) {
					return usageErrorf("--verify only applies to delegate edit")
				}
				if verify == "" || strings.ContainsAny(verify, "\r\n") {
					return usageErrorf("--verify expects one single-line command")
				}
			}
			return notImplemented("delegate")
		},
	}
	useGlobalFlags(cmd)
	return cmd
}
