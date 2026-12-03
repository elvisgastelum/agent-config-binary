// Command agi installs and manages agent configuration. Release builds set
// internal/version.Version with -ldflags "-X .../internal/version.Version=x.y.z".
package main

import (
	"os"

	"github.com/elvisgastelum/agent-config/internal/cli"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], os.Stdout, os.Stderr))
}
