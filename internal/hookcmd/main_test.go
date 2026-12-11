package hookcmd

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// TestMain lets the test binary stand in for agi: with HOOKCMD_FAKE_AGI=1 it prints its
// arguments, drains stdin and exits with HOOKCMD_FAKE_AGI_EXIT (default 0).
func TestMain(m *testing.M) {
	if paths.FromOS().Var("HOOKCMD_FAKE_AGI") == "1" {
		fmt.Println(strings.Join(os.Args[1:], " "))
		_, _ = io.Copy(io.Discard, os.Stdin)
		code, _ := strconv.Atoi(paths.FromOS().Var("HOOKCMD_FAKE_AGI_EXIT"))
		os.Exit(code)
	}
	os.Exit(m.Run())
}
