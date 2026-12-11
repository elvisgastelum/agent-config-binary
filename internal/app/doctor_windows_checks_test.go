package app_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

type fakeCall struct {
	name string
	args []string
}

type fakeRunner struct {
	calls []fakeCall
	// out maps a command name to its stdout; a name in fail returns an error.
	out  map[string]string
	fail map[string]bool
}

func (f *fakeRunner) Run(name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, fakeCall{name, args})
	if f.fail[name] {
		return nil, errors.New("exit status 9009")
	}
	return []byte(f.out[name]), nil
}

func winEnv(t *testing.T, vars map[string]string, r *fakeRunner) *env {
	t.Helper()
	e := newEnv(t)
	e.a.GOOS = "windows"
	e.a.Getenv = func(k string) string { return vars[k] }
	e.a.Runner = r
	return e
}

var baselineNames = []string{"claude", "opencode", "codex", "pi", "fake-before-gentle", "gentle-ai", "managed files", "installed version"}

func TestDoctorWindowsOtherOSUnchanged(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		r := &fakeRunner{}
		e := winEnv(t, nil, r)
		e.a.GOOS = goos
		e.found["claude"] = true
		if got := names(doctor(t, e)); !slices.Equal(got, baselineNames) {
			t.Errorf("%s names = %v", goos, got)
		}
		if len(r.calls) != 0 {
			t.Errorf("%s ran %v", goos, r.calls)
		}
	}
}

func TestDoctorWindowsNames(t *testing.T) {
	e := winEnv(t, nil, &fakeRunner{})
	e.found["claude"] = true
	want := []string{"claude", "opencode", "codex", "pi", "fake-before-gentle", "gentle-ai", "git bash", "sqlite", "managed files", "installed version"}
	if got := names(doctor(t, e)); !slices.Equal(got, want) {
		t.Fatalf("names = %v, want %v", got, want)
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	put(t, path, "x")
}

func gitBash(t *testing.T, e *env) app.Check {
	t.Helper()
	got := find(doctor(t, e), "git bash")
	if len(got) != 1 {
		t.Fatalf("git bash lines = %v", got)
	}
	return got[0]
}

const wantGitBashMissing = "not found (looked for bash.exe in Git for Windows' usual locations and on PATH); planning-guard denies .plans store commands sent through PowerShell or cmd, so install Git for Windows: `winget install --id Git.Git -e` or https://git-scm.com/download/win"

func TestDoctorWindowsGitBashEnvPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bash.exe")
	touch(t, p)
	e := winEnv(t, map[string]string{"CLAUDE_CODE_GIT_BASH_PATH": p}, &fakeRunner{})
	if c := gitBash(t, e); !c.OK || c.Detail != "found, "+p {
		t.Fatalf("got %+v", c)
	}
}

func TestDoctorWindowsGitBashProgramFiles(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "Git", "bin", "bash.exe")
	touch(t, p)
	e := winEnv(t, map[string]string{"ProgramFiles": root}, &fakeRunner{})
	if c := gitBash(t, e); !c.OK || c.Detail != "found, "+p {
		t.Fatalf("got %+v", c)
	}
}

func TestDoctorWindowsGitBashUsrBinLocalAppData(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "Programs", "Git", "usr", "bin", "bash.exe")
	touch(t, p)
	e := winEnv(t, map[string]string{"LocalAppData": root}, &fakeRunner{})
	if c := gitBash(t, e); !c.OK || c.Detail != "found, "+p {
		t.Fatalf("got %+v", c)
	}
}

func TestDoctorWindowsGitBashCapturedEnvAnyCase(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "Programs", "Git", "bin", "bash.exe")
	touch(t, p)
	e := winEnv(t, nil, &fakeRunner{})
	e.a.Getenv = nil
	e.a.Engine.Paths = paths.New(map[string]string{"HOME": e.home, "LOCALAPPDATA": root, "ProgramFiles": ""}, paths.Posix(), func() string { return e.home })
	if c := gitBash(t, e); !c.OK || c.Detail != "found, "+p {
		t.Fatalf("got %+v", c)
	}
}

func TestDoctorWindowsGitBashLookPath(t *testing.T) {
	e := winEnv(t, nil, &fakeRunner{})
	e.found["bash"] = true
	if c := gitBash(t, e); !c.OK || c.Detail != "found, /bin/bash" {
		t.Fatalf("got %+v", c)
	}
}

func TestDoctorWindowsGitBashIgnoresWSLLauncher(t *testing.T) {
	for _, p := range []string{`C:\Windows\System32\bash.exe`, `C:/Windows/System32/bash.exe`, `C:\Users\u\AppData\Local\Microsoft\WindowsApps\bash.exe`} {
		e := winEnv(t, nil, &fakeRunner{})
		e.a.LookPath = func(string) (string, error) { return p, nil }
		if c := gitBash(t, e); c.OK || c.Detail != wantGitBashMissing {
			t.Fatalf("%s: got %+v", p, c)
		}
	}
}

func sqliteLine(t *testing.T, e *env) app.Check {
	t.Helper()
	got := find(doctor(t, e), "sqlite")
	if len(got) != 1 {
		t.Fatalf("sqlite lines = %v", got)
	}
	return got[0]
}

func callNames(r *fakeRunner) []string {
	var out []string
	for _, c := range r.calls {
		out = append(out, c.name)
	}
	return out
}

func TestDoctorWindowsSQLite3Works(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"sqlite3": "1\n"}}
	c := sqliteLine(t, winEnv(t, nil, r))
	if !c.OK || c.Detail != "`sqlite3` runs SELECT 1" {
		t.Fatalf("got %+v", c)
	}
	if len(r.calls) != 1 || !slices.Equal(r.calls[0].args, []string{":memory:", "SELECT 1;"}) {
		t.Fatalf("calls = %v", r.calls)
	}
}

func TestDoctorWindowsSQLitePythonFallback(t *testing.T) {
	r := &fakeRunner{fail: map[string]bool{"sqlite3": true, "python3": true}, out: map[string]string{"python": "(1,)\n"}}
	c := sqliteLine(t, winEnv(t, nil, r))
	if !c.OK || c.Detail != "`python -m sqlite3` runs SELECT 1" {
		t.Fatalf("got %+v", c)
	}
	if got := callNames(r); !slices.Equal(got, []string{"sqlite3", "python3", "python"}) {
		t.Fatalf("calls = %v", got)
	}
}

func TestDoctorWindowsSQLiteNoneWorks(t *testing.T) {
	r := &fakeRunner{fail: map[string]bool{"sqlite3": true, "python3": true, "python": true, "py": true}}
	c := sqliteLine(t, winEnv(t, nil, r))
	want := "none of sqlite3, python3, python or py -3 runs SELECT 1 (python3 may be the Microsoft Store stub); the planning store commands need one: install Python 3.12 or later (`winget install --id Python.Python.3.12 -e` or https://www.python.org/downloads/windows/) or sqlite3 (`winget install --id SQLite.SQLite -e`)"
	if c.OK || c.Detail != want {
		t.Fatalf("got %+v", c)
	}
	var argv []string
	for _, call := range r.calls {
		argv = append(argv, call.name+" "+strings.Join(call.args, " "))
	}
	wantArgv := []string{
		"sqlite3 :memory: SELECT 1;",
		"python3 -m sqlite3 :memory: SELECT 1;",
		"python -m sqlite3 :memory: SELECT 1;",
		"py -3 -m sqlite3 :memory: SELECT 1;",
	}
	if !slices.Equal(argv, wantArgv) {
		t.Fatalf("argv = %q", argv)
	}
	if got := r.calls[3].args; !slices.Equal(got, []string{"-3", "-m", "sqlite3", ":memory:", "SELECT 1;"}) {
		t.Fatalf("py args = %q", got)
	}
}

func TestDoctorWindowsSQLiteOutputWithoutOneFails(t *testing.T) {
	r := &fakeRunner{out: map[string]string{"sqlite3": "oops\n"}, fail: map[string]bool{"python3": true, "python": true, "py": true}}
	c := sqliteLine(t, winEnv(t, nil, r))
	if c.OK || len(r.calls) != 4 {
		t.Fatalf("got %+v, %d calls", c, len(r.calls))
	}
}
