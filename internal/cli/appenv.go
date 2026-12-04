package cli

import (
	"context"
	"fmt"
	"io"
	"os/exec"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/migrate"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// appKey is the context key of the app the preflight built.
type appKey struct{}

// withApp stores a in the command context.
func withApp(cmd *cobra.Command, a *app.App) {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	cmd.SetContext(context.WithValue(ctx, appKey{}, a))
}

// newApp builds the App over the OS paths after moving a legacy model-ladder layout,
// reporting each move and warning on stderr like the TypeScript CLI.
// The preflight builds it once and stores it in the command context; later calls reuse it.
func newApp(cmd *cobra.Command) *app.App {
	if ctx := cmd.Context(); ctx != nil {
		if a, ok := ctx.Value(appKey{}).(*app.App); ok {
			return a
		}
	}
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

// jsonFlag reads the global --json flag.
func jsonFlag(cmd *cobra.Command) (bool, error) {
	return cmd.Flags().GetBool("json")
}
