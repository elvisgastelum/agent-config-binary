// Package cli implements the agi command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/version"
)

// NewRootCommand builds the agi root command with all subcommands.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:     "agi",
		Short:   "Install and manage agent configuration for Claude Code, Codex and other runtimes",
		Version: version.Version,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErrorf("unknown command %q", args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			// Without a TTY the TS CLI prints help to stderr and exits 2; the TUI comes later.
			// The TS CLI prints this after the help, without the "Run agent-config --help" line.
			_, _ = fmt.Fprint(cmd.ErrOrStderr(), helpText()+"\n\nerror: no terminal for the TUI; pass a command.\n")
			return exitPrinted(ExitUsage)
		},
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	// Drop cobra's auto "help" command; "help" falls through to the unknown-command usage error.
	root.SetHelpCommand(&cobra.Command{Use: "no-help", Hidden: true})
	// Every --help prints the same root usage text, as in the TS CLI.
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), helpText())
	})
	root.SetVersionTemplate("{{.Version}}\n")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &ExitError{Code: ExitUsage, Err: err}
	})
	// List each command's aliases on its line in the help output.
	cobra.AddTemplateFunc("aliasSuffix", func(c *cobra.Command) string {
		if len(c.Aliases) == 0 {
			return ""
		}
		return " (aliases: " + strings.Join(c.Aliases, ", ") + ")"
	})
	root.SetUsageTemplate(strings.ReplaceAll(root.UsageTemplate(),
		"{{rpad .Name .NamePadding }} {{.Short}}",
		"{{rpad .Name .NamePadding }} {{.Short}}{{aliasSuffix .}}"))

	root.AddCommand(newInstallCommand())
	root.AddCommand(newCatalogCommand())
	root.AddCommand(newStatusCommand())
	root.AddCommand(newDoctorCommand())
	root.AddCommand(newConfigCommand())
	root.AddCommand(newUninstallCommand())
	root.AddCommand(newSelfUpdateCommand())
	root.AddCommand(newFixClaudeCodeCommand())
	root.AddCommand(newDelegateCommand())
	root.AddCommand(newHookCommand())
	root.AddCommand(newStatuslineCommand())

	// Positional-argument validation failures are usage errors.
	for _, sub := range root.Commands() {
		if validate := sub.Args; validate != nil {
			sub.Args = func(cmd *cobra.Command, args []string) error {
				if err := validate(cmd, args); err != nil {
					return &ExitError{Code: ExitUsage, Err: err}
				}
				return nil
			}
		}
	}
	return root
}

// printVersion writes the version like out() of cli.ts: the bare version, or one JSON document.
func printVersion(w io.Writer, asJSON bool) {
	if asJSON {
		_, _ = fmt.Fprintf(w, "{\n  \"version\": %q\n}\n", version.Version)
		return
	}
	_, _ = fmt.Fprintf(w, "%s\n", version.Version)
}

// Execute runs the CLI with args and returns the process exit code.
func Execute(args []string, stdout, stderr io.Writer) int {
	// TS answers `--version --json` (cli.ts values.version) with one JSON document.
	if len(args) > 0 && (args[0] == "--version" || args[0] == "-v") && slices.Contains(args, "--json") {
		printVersion(stdout, true)
		return ExitOK
	}
	root := NewRootCommand()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.Execute(); err != nil {
		if !errors.Is(err, errPrinted) {
			_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
			if ExitCode(err) == ExitUsage {
				_, _ = fmt.Fprint(stderr, "Run agent-config --help for usage.\n")
			}
		}
		return ExitCode(err)
	}
	return ExitOK
}
