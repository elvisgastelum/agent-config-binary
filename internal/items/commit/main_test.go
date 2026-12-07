package commit

import (
	"os"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
)

// TestMain plans the guard hook entry as if its guard were ported, so these tests pin the
// entry it installs; the real-agi golden replay checks what this build installs.
func TestMain(m *testing.M) {
	hookcmd.AssumeImplemented()
	os.Exit(m.Run())
}
