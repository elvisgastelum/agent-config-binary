// Package cli implements the agi command line.
package cli

import (
	"fmt"
	"io"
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
			cmd.SetOut(cmd.ErrOrStderr())
			_ = cmd.Help()
			// The trailing period matches the TS CLI message, so ST1005 is suppressed here.
			return &ExitError{Code: ExitUsage, Err: fmt.Errorf("no terminal for the TUI; pass a command.")} //nolint:staticcheck // ST1005: TS wording
		},
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	// Drop cobra's auto "help" command; "help" falls through to the unknown-command usage error.
	root.SetHelpCommand(&cobra.Command{Use: "no-help", Hidden: true})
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

// Execute runs the CLI with args and returns the process exit code.
func Execute(args []string, stdout, stderr io.Writer) int {
	root := NewRootCommand()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.Execute(); err != nil {
		_, _ = fmt.Fprintf(stderr, "agi: %v\n", err)
		return ExitCode(err)
	}
	return ExitOK
}
