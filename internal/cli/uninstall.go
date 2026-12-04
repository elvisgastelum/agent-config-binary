package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func newUninstallCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "uninstall [item]",
		Short: "remove an installed item and restore what it replaced",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			r := newRunner(cmd)
			v := newFlagValues(cmd)
			if v.flag("version") {
				printVersion(r.out, v.flag("json"))
				return nil
			}
			r.app = newApp(cmd)
			if err := refuseMisplaced(v); err != nil {
				return err
			}
			itemID := ""
			if len(args) > 0 {
				itemID = args[0]
			}
			if err := refuseCatalogFlags(v, itemID, true); err != nil {
				return err
			}
			return r.uninstall(itemID, v)
		},
	}
	addCatalogFlags(cmd)
	return cmd
}

// recordsJSON is the records as the manifest file writes them.
func recordsJSON(records []*manifest.Record) (*jsonc.Value, error) {
	doc, errs := jsonc.Parse(manifest.Encode(&manifest.Manifest{Records: records}), nil)
	if len(errs) > 0 || doc == nil {
		return nil, fmt.Errorf("could not encode the manifest records")
	}
	list, ok := doc.Get("records")
	if !ok {
		return nil, fmt.Errorf("could not encode the manifest records")
	}
	return list, nil
}

func (r *runner) uninstall(itemID string, v flagValues) error {
	asJSON := v.flag("json")
	dry := v.flag("dry-run")
	var selected []tiers.Runtime
	for _, name := range v.list("runtime") {
		if !tiers.IsRuntime(name) {
			return usageErrorf("unknown runtime %q", name)
		}
		selected = append(selected, tiers.Runtime(name))
	}
	key := ""
	if itemID != "" {
		item, project, err := r.catalogTarget(itemID, v, true)
		if err != nil {
			return err
		}
		key = catalog.EntryKey(item.ID, project)
	}
	m, err := manifest.Load(r.app.Paths().StatePaths().Manifest)
	if err != nil {
		return err
	}
	var entries []*manifest.Record
	for _, rec := range m.Records {
		if (key == "" || (rec.Item != nil && *rec.Item == key)) &&
			(len(selected) == 0 || slices.Contains(selected, rec.Runtime)) {
			entries = append(entries, rec)
		}
	}
	// Nothing on disk: still forget a saved entry so `install` does not bring it back.
	if len(entries) == 0 && key != "" && !dry {
		if _, err := r.app.UninstallSelection(app.Selection{Key: key, Runtimes: selected}, false); err != nil {
			return err
		}
	}
	if len(entries) == 0 {
		r.output(asJSON, jsonc.NewObject(member("results", jsonc.NewArray())), "Nothing to uninstall.")
		return nil
	}
	if dry {
		list, err := recordsJSON(entries)
		if err != nil {
			return err
		}
		lines := make([]string, len(entries))
		for i, e := range entries {
			lines[i] = fmt.Sprintf("remove  %s  %s", e.Label, r.app.Tildify(e.Path))
		}
		r.output(asJSON, jsonc.NewObject(member("entries", list)), strings.Join(lines, "\n"))
		return nil
	}
	if !v.flag("yes") {
		if !r.stdinTTY {
			r.errorf("error: refusing to uninstall without --yes outside a terminal.\n")
			return exitPrinted(ExitUsage)
		}
		if !r.confirm(fmt.Sprintf("Undo %d change(s)?", len(entries))) {
			return exitPrinted(ExitCancelled)
		}
	}
	out, err := r.app.UninstallSelection(app.Selection{Key: key, Runtimes: selected}, v.flag("force"))
	if err != nil {
		return err
	}
	results := make([]*jsonc.Value, len(out.Results))
	lines := make([]string, len(out.Results))
	for i, res := range out.Results {
		ms := []jsonc.Member{
			member("path", jsonc.NewString(res.Record.Path)),
			member("label", jsonc.NewString(res.Record.Label)),
			member("outcome", jsonc.NewString(string(res.Outcome))),
		}
		note := ""
		if res.Note != "" {
			ms = append(ms, member("note", jsonc.NewString(res.Note)))
			note = "  (" + res.Note + ")"
		}
		results[i] = jsonc.NewObject(ms...)
		lines[i] = fmt.Sprintf("%-13s %s  %s%s", string(res.Outcome), res.Record.Label, r.app.Tildify(res.Record.Path), note)
	}
	r.output(asJSON, jsonc.NewObject(member("results", jsonc.NewArray(results...))), strings.Join(lines, "\n"))
	for _, e := range out.RestoreErrors {
		r.errorf("error: could not restore %s (%s): %s\n", e.Op.Label, e.Op.Path, e.Err)
	}
	if len(out.RestoreErrors) > 0 {
		return exitPrinted(ExitFailure)
	}
	// Finished, but files edited after install were kept: re-run with --force to remove them.
	if slices.ContainsFunc(out.Results, func(res ops.UndoResult) bool { return res.Outcome == ops.UndoKeptModified }) {
		return exitPrinted(ExitPartial)
	}
	return nil
}
