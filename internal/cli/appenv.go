package cli

import (
	"fmt"
	"io"
	"os/exec"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/migrate"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// newApp builds the App over the OS paths after moving a legacy model-ladder layout,
// reporting each move and warning on stderr like the TypeScript CLI.
func newApp(cmd *cobra.Command) *app.App {
	p := paths.FromOS()
	res := migrate.LegacyLayout(p)
	w := cmd.ErrOrStderr()
	for _, dir := range res.Moved {
		_, _ = fmt.Fprintf(w, "agent-config: moved %s to its agent-config location (renamed from model-ladder)\n", dir)
	}
	for _, warning := range res.Warnings {
		_, _ = fmt.Fprintf(w, "agent-config: warning: %s; continuing with the current layout\n", warning)
	}
	a := app.New(p)
	a.LookPath = exec.LookPath
	return a
}

// writeOut prints data as indented JSON when asJSON is set, else text, plus a newline.
func writeOut(w io.Writer, asJSON bool, data *jsonc.Value, text string) error {
	var err error
	if asJSON {
		_, err = io.WriteString(w, jsonc.MarshalIndent(data, "  ")+"\n")
	} else {
		_, err = io.WriteString(w, text+"\n")
	}
	return err
}

// addJSONFlag registers the local --json flag.
func addJSONFlag(cmd *cobra.Command) {
	cmd.Flags().Bool("json", false, "print JSON")
}

func jsonFlag(cmd *cobra.Command) (bool, error) {
	return cmd.Flags().GetBool("json")
}
