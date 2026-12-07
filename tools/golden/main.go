// Command golden records parity goldens from the pinned TypeScript agent-config CLI.
//
// Usage: go run ./tools/golden <record|hooks|pin-check|list> [flags]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const defaultRepo = "git@github.com:elvisgastelum/agent-config.git"

// errUsage marks a command-line usage error (exit code 2).
var errUsage = errors.New("usage")

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: golden <record|hooks|pin-check|list> [flags]")
		return 2
	}
	var err error
	switch args[0] {
	case "record":
		err = cmdRecord(args[1:], stderr)
	case "hooks":
		err = cmdHooks(args[1:], stderr)
	case "pin-check":
		err = cmdPinCheck(args[1:], stdout, stderr)
	case "list":
		for _, c := range ListCases() {
			_, _ = fmt.Fprintln(stdout, c)
		}
	default:
		_, _ = fmt.Fprintf(stderr, "golden: unknown command %q\n", args[0])
		return 2
	}
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		return 2
	default:
		_, _ = fmt.Fprintf(stderr, "golden: %v\n", err)
		return 1
	}
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func cmdRecord(args []string, stderr io.Writer) error {
	fs := newFlagSet("record", stderr)
	opts := RecordOptions{}
	fs.StringVar(&opts.Repo, "repo", defaultRepo, "TypeScript agent-config git URL")
	fs.StringVar(&opts.TSDir, "ts-dir", "", "existing checkout of the TS_REF tag")
	fs.StringVar(&opts.Out, "out", "", "golden root; each group writes to <out>/<group> (default <root>/testdata/golden)")
	fs.StringVar(&opts.Group, "group", "all", "group to record: all, "+strings.Join(Groups(), ", "))
	fs.StringVar(&opts.Node, "node", "", "node binary (default: PATH lookup)")
	fs.IntVar(&opts.Jobs, "jobs", min(runtime.NumCPU(), 8), "parallel scenarios")
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	if _, err := parseGroup(opts.Group); err != nil {
		_, _ = fmt.Fprintf(stderr, "golden: %v\n", err)
		return errUsage
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	opts.Root = root
	if opts.Out == "" {
		opts.Out = filepath.Join(root, "testdata", "golden")
	}
	return Record(opts, stderr)
}

func cmdPinCheck(args []string, stdout, stderr io.Writer) error {
	fs := newFlagSet("pin-check", stderr)
	repo := fs.String("repo", defaultRepo, "TypeScript agent-config git URL")
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	ref, err := ReadTSRef(root)
	if err != nil {
		return err
	}
	msg, err := PinCheck(*repo, ref)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(stdout, msg)
	return nil
}

// repoRoot walks up from the working directory to the directory holding go.mod.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the working directory")
		}
		dir = parent
	}
}
