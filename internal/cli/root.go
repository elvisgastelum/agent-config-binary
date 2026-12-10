// Package cli implements the agi command line.
package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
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
			if stdioIsTerminal() {
				return runTUI(cmd)
			}
			// Mintty has no Windows console, so say what to run instead of printing help.
			if stdioIsMintty() {
				_, _ = fmt.Fprint(cmd.ErrOrStderr(), tuiapp.MinttyMessage)
				return exitPrinted(ExitUsage)
			}
			// Without a TTY the TS CLI prints help to stderr and exits 2.
			// The TS CLI prints this after the help, without the "Run agent-config --help" line.
			_, _ = fmt.Fprint(cmd.ErrOrStderr(), helpText()+"\n\nerror: no terminal for the TUI; pass a command.\n")
			return exitPrinted(ExitUsage)
		},
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	// Drop cobra's auto "help" command; "help" falls through to the unknown-command usage error.
	// The stand-in is itself an unknown command, after the preflight like any other.
	noHelp := &cobra.Command{
		Use:    "no-help",
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return usageErrorf("unknown command %q", cmd.Name())
		},
	}
	useGlobalFlags(noHelp)
	root.SetHelpCommand(noHelp)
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
	root.AddCommand(newFinishUpgradeCommand())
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
	return executeWith(args, nil, stdout, stderr)
}

// executeWith is Execute reading stdin from stdin, or os.Stdin when it is nil.
func executeWith(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	root := NewRootCommand()
	// One parseArgs call covers every command in TS; hook and statusline parse their own.
	positionals, err := checkParseArgs(args)
	if err != nil {
		if c, _, ferr := root.Find(args); ferr != nil || (c.Name() != "hook" && c.Name() != "statusline") {
			report(stderr, err)
			return ExitCode(err)
		}
	}
	args = hoistCommand(root, args, positionals)
	root.SetArgs(args)
	if stdin != nil {
		root.SetIn(stdin)
	}
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.Execute(); err != nil {
		report(stderr, err)
		return ExitCode(err)
	}
	return ExitOK
}

// hoistCommand moves a command that only appears after "--" to just before it: TS takes the
// command from positionals[0] wherever it came from.
func hoistCommand(root *cobra.Command, args, positionals []string) []string {
	dash := slices.Index(args, "--")
	if dash < 0 || len(positionals) == 0 || len(positionals) != len(args)-dash-1 {
		return args
	}
	name := positionals[0]
	if !slices.ContainsFunc(root.Commands(), func(c *cobra.Command) bool { return c.Name() == name || c.HasAlias(name) }) {
		return args
	}
	out := slices.Clone(args[:dash])
	out = append(out, name, "--")
	return append(out, args[dash+2:]...)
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
