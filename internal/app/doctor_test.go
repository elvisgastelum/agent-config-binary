package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

func doctor(t *testing.T, e *env) []app.Check {
	t.Helper()
	out, err := e.a.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func find(checks []app.Check, name string) []app.Check {
	var out []app.Check
	for _, c := range checks {
		if c.Name == name {
			out = append(out, c)
		}
	}
	return out
}

func names(checks []app.Check) []string {
	var out []string
	for _, c := range checks {
		out = append(out, c.Name)
	}
	return out
}

func TestDoctorBaseline(t *testing.T) {
	e := newEnv(t)
	// The baseline is the check list every OS shares; the Windows-only git bash and sqlite
	// checks have their own tests (doctor_windows_checks_test.go).
	e.a.GOOS = "linux"
	e.found["claude"] = true
	checks := doctor(t, e)
	want := []string{"claude", "opencode", "codex", "pi", "fake-before-gentle", "gentle-ai", "managed files", "installed version"}
	if got := names(checks); !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
	byName := map[string]app.Check{}
	for _, c := range checks {
		byName[c.Name] = c
	}
	if c := byName["claude"]; !c.OK || len(c.Detail) < 12 || c.Detail[:12] != "cli on PATH," {
		t.Errorf("claude = %+v", c)
	}
	for _, n := range []string{"opencode", "codex", "pi"} {
		if c := byName[n]; c.OK || c.Detail != "not installed" {
			t.Errorf("%s = %+v", n, c)
		}
	}
	if c := byName["gentle-ai"]; !c.OK || c.Detail != "not installed (review-models skips)" {
		t.Errorf("gentle-ai = %+v", c)
	}
	if c := byName["managed files"]; !c.OK || c.Detail != "all as installed" {
		t.Errorf("managed files = %+v", c)
	}
	if c := byName["installed version"]; !c.OK || c.Detail != "all at 9.9.9" {
		t.Errorf("installed version = %+v", c)
	}
}

func TestDoctorOtherVersion(t *testing.T) {
	e := newEnv(t)
	e.a.Engine.Version = "1.0.0"
	install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude)), nil)
	e.a.Engine.Version = "9.9.9"
	got := find(doctor(t, e), "installed version")
	want := "1 installed by another version (1.0.0); run `agent-config install` to bring them to 9.9.9"
	if len(got) != 1 || got[0].Detail != want {
		t.Errorf("installed version = %+v", got)
	}
}

func TestDoctorCodexMultiAgent(t *testing.T) {
	e := newEnv(t)
	put(t, filepath.Join(e.a.Paths().CodexDir(), "config.toml"), "[features]\n")
	got := find(doctor(t, e), "codex multi_agent")
	if len(got) != 1 || got[0].OK {
		t.Errorf("codex multi_agent = %+v", got)
	}
	put(t, filepath.Join(e.a.Paths().CodexDir(), "config.toml"), "[features]\nmulti_agent = true\n")
	got = find(doctor(t, e), "codex multi_agent")
	if len(got) != 1 || !got[0].OK || got[0].Detail != "enabled" {
		t.Errorf("enabled = %+v", got)
	}
}

func TestDoctorProjectHooks(t *testing.T) {
	e := newEnv(t)
	put(t, filepath.Join(e.proj, ".claude", "settings.json"),
		`{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"agi","args":["hook","x"]}]}]}}`)
	got := find(doctor(t, e), "project hooks")
	if len(got) != 1 || got[0].OK {
		t.Fatalf("without agi: %+v", got)
	}
	e.found["agi"] = true
	if got := find(doctor(t, e), "project hooks"); len(got) != 0 {
		t.Errorf("with agi: %+v", got)
	}
}

// TestDoctorProjectHooksOnceForTwoSpellings: a project reached through a symlink (the macOS
// temp dir is /var/... and /private/var/...) is checked once, not once per spelling.
func TestDoctorProjectHooksOnceForTwoSpellings(t *testing.T) {
	e := newEnv(t)
	put(t, filepath.Join(e.proj, ".claude", "settings.json"),
		`{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"agi","args":["hook","x"]}]}]}}`)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(e.proj, link); err != nil {
		t.Skipf("no symlinks: %v", err)
	}
	e.a.Cwd = link
	install(t, e, cfgWith(entry("fake-shared", e.proj, tiers.Codex)), nil)
	got := find(doctor(t, e), "project hooks")
	if len(got) != 1 || got[0].OK {
		t.Fatalf("two spellings of one project: %+v", got)
	}
}

func TestRegisterCheck(t *testing.T) {
	checks := doctor(t, newEnv(t))
	names := names(checks)
	i := slices.Index(names, "fake-before-gentle")
	if i < 0 || i+1 >= len(names) || names[i+1] != "gentle-ai" {
		t.Errorf("names = %v", names)
	}
	defer func() {
		if recover() == nil {
			t.Error("a duplicate name did not panic")
		}
	}()
	app.RegisterCheck("gentle-ai", app.OrderGentleAI, func(app.DoctorEnv) ([]app.Check, error) { return nil, nil })
}
