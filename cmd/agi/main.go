// Command agi installs and manages agent configuration. Release builds set
// internal/version.Version with -ldflags "-X .../internal/version.Version=x.y.z".
package main

import (
	"os"

	"github.com/elvisgastelum/agent-config/internal/cli"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	// Registers every catalog item.
	_ "github.com/elvisgastelum/agent-config/internal/items/all"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/selfupdate"
)

func main() {
	// Processes agi starts must be able to reach the hook shim again.
	_ = os.Unsetenv(hookcmd.ShimEnv)
	// Finish a Windows self-update: delete the old agi.exe and repair an interrupted swap.
	_ = selfupdate.CleanupAfterUpdate(paths.FromOS())
	os.Exit(cli.Execute(os.Args[1:], os.Stdout, os.Stderr))
}
