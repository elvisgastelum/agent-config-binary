//go:build windows

package app_test

import "testing"

// TestDoctorWindowsNative runs the Windows checks against the real machine; windows-latest has
// Git for Windows and Python.
func TestDoctorWindowsNative(t *testing.T) {
	e := newEnv(t)
	e.a.LookPath = nil
	e.a.Getenv = nil
	e.a.Runner = nil
	e.a.GOOS = ""
	checks := doctor(t, e)
	for _, name := range []string{"git bash", "sqlite"} {
		got := find(checks, name)
		if len(got) != 1 {
			t.Fatalf("%s lines = %v", name, got)
		}
		t.Logf("%s: %s", name, got[0].Detail)
		if !got[0].OK {
			t.Errorf("%s not OK: %s", name, got[0].Detail)
		}
	}
}
