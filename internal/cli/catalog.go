package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/catalog"
)

func newCatalogCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "catalog",
		Short: "list catalog items and where they are installed",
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
			entries, err := a.Status()
			if err != nil {
				return err
			}
			files := func(key string) int {
				n := 0
				for _, e := range entries {
					if e.Record.Item != nil && *e.Record.Item == key {
						n++
					}
				}
				return n
			}
			items := catalog.Items()
			width := 0
			for _, it := range items {
				width = max(width, len(it.ID))
			}
			indent := strings.Repeat(" ", width+1)
			blocks := make([]string, 0, len(items))
			for _, it := range items {
				installed := []string{}
				for _, e := range cfg.Catalog {
					if e.Item != it.ID {
						continue
					}
					runtimes := make([]string, 0, len(e.Runtimes))
					for _, r := range e.Runtimes {
						runtimes = append(runtimes, string(r))
					}
					installed = append(installed, catalog.ScopeLabel(e.Project)+" ("+strings.Join(runtimes, ", ")+")")
				}
				where := "no"
				if len(installed) > 0 {
					where = strings.Join(installed, "; ")
				}
				hint := " [--project <dir>]"
				if it.UserOnly {
					hint = ""
				}
				blocks = append(blocks, strings.Join([]string{
					fmt.Sprintf("%-*s %s", width, it.ID, it.Title),
					indent + it.Description,
					indent + "installed: " + where,
					indent + "install: agent-config install " + it.ID + hint,
				}, "\n"))
			}
			return writeOut(cmd.OutOrStdout(), asJSON, catalog.JSON(cfg, files), strings.Join(blocks, "\n\n"))
		},
	}
	useGlobalFlags(cmd)
	return cmd
}
