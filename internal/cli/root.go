// Package cli implements the agi command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/elvisgastelum/agent-config/internal/version"
)

// NewRootCommand builds the agi root command with all subcommands.
func NewRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "agi",
		Short: "Install and manage agent configuration for Claude Code, Codex and other runtimes",
		Args:  cobra.ArbitraryArgs,
		// The version answer, migration and flag refusals come before the command switch.
		PersistentPreRunE: preflight,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return usageErrorf("unknown command %q", args[0])
			}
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
		// TS answers --version before --help.
		if on, _ := cmd.Flags().GetBool("version"); on {
			asJSON, _ := cmd.Flags().GetBool("json")
			printVersion(cmd.OutOrStdout(), asJSON)
			return
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), helpText())
	})
	useGlobalFlags(root)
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
	newHookCmd, newStatuslineCmd := newHookCommand(), newStatuslineCommand()
	root.AddCommand(newHookCmd)
	root.AddCommand(newStatuslineCmd)

	// hook and statusline parse their own arguments: no preflight, no global flags.
	for _, sub := range []*cobra.Command{newHookCmd, newStatuslineCmd} {
		sub.PersistentPreRunE = noPreflight
		sub.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
			return &ExitError{Code: ExitUsage, Err: err}
		})
	}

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
	root := NewRootCommand()
	// One parseArgs call covers every command in TS; hook and statusline parse their own.
	if _, err := checkParseArgs(args); err != nil {
		if c, _, ferr := root.Find(args); ferr != nil || (c.Name() != "hook" && c.Name() != "statusline") {
			report(stderr, err)
			return ExitCode(err)
		}
	}
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.Execute(); err != nil {
		report(stderr, err)
		return ExitCode(err)
	}
	return ExitOK
}

// report prints err the usual way unless the command already printed it.
func report(stderr io.Writer, err error) {
	if errors.Is(err, errPrinted) {
		return
	}
	_, _ = fmt.Fprintf(stderr, "error: %v\n", err)
	if ExitCode(err) == ExitUsage {
		_, _ = fmt.Fprint(stderr, "Run agent-config --help for usage.\n")
	}
}
