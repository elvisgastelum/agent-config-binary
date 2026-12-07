// Command verifyroot writes the Sigstore public-good trusted root (fetched
// through TUF) as JSON, for the published-release test in internal/verify.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/elvisgastelum/agent-config/internal/verify"
)

func main() {
	out := flag.String("out", "", "file to write the trusted root to (default stdout)")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "verifyroot:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	tr, err := verify.PublicGoodTrustedRoot("")
	if err != nil {
		return err
	}
	data, err := tr.MarshalJSON()
	if err != nil {
		return err
	}
	if out == "" {
		_, err = os.Stdout.Write(append(data, '\n'))
		return err
	}
	return os.WriteFile(out, append(data, '\n'), 0o644)
}
