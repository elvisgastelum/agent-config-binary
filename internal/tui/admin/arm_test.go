package admin

import (
	"os"
	"testing"
	"time"
)

// TestMain shortens the arming delay; tests call Settle after a confirmation shows, and the
// double-key tests that need a long delay set their own.
func TestMain(m *testing.M) {
	armDelay = 30 * time.Millisecond
	os.Exit(m.Run())
}

// Settle waits until the confirmation that just showed accepts keys.
func Settle() {
	deadline := time.Now().Add(5 * time.Second)
	for g := lastGuard.Load(); g != nil && g.disarmed.Load() && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
}

// useArmDelay sets the arming delay for the test.
func useArmDelay(t testing.TB, d time.Duration) {
	t.Helper()
	old := armDelay
	armDelay = d
	t.Cleanup(func() { armDelay = old })
}
