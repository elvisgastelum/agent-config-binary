package homebrew_test

import (
	"flag"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/elvisgastelum/agent-config/tests/packages/internal/tshandoff"
)

// The repository reads no environment outside internal/paths, so the hand-off
// test is opted in and configured with test flags instead.
//
// runHandoff opts in to the hand-off test: it clones the TypeScript CLI and runs
// its real installer, so a plain `go test ./...` never runs it.
var runHandoff = flag.Bool("handoff", false, "run finish-upgrade from the installed cask over a real TypeScript agent-config install (clones the TypeScript repo)")

var tsRef = flag.String("ts-ref", tshandoff.DefaultRef, "TypeScript agent-config git ref to install")

var tsRepo = flag.String("ts-repo", tshandoff.DefaultRepo, "TypeScript agent-config repository (URL or local path)")

func TestBrewHandoff(t *testing.T) {
	if !*runHandoff {
		t.Skip("pass -handoff to run finish-upgrade from the installed cask over a real TypeScript agent-config install")
	}
	for _, tool := range []string{"node", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not found on PATH", tool)
		}
	}
	version, installOut := installSnapshotCask(t)

	prefix := brew(t, "--prefix")
	info := brew(t, "info", "--cask", tapName+"/agent-config")
	wantAgi := filepath.Join(prefix, "bin", "agi")
	agi := tshandoff.CheckMessage(t, installOut+"\n"+info, wantAgi)

	// The cask is system-wide and the TypeScript installs live in sandbox HOMEs,
	// so the order of brew install and the scenarios does not matter: each
	// scenario is created after the install and sees the cask only through PATH.
	// brew runs with the real environment; the TypeScript CLI and agi run with
	// the scenario Env.
	clone := tshandoff.Clone(t, *tsRepo, *tsRef)
	tshandoff.CheckHandoff(t, agi, version, func() *tshandoff.Scenario {
		return tshandoff.NewScenario(t, clone, *tsRepo, *tsRef, []string{filepath.Dir(wantAgi)})
	})
}
