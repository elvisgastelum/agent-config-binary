package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CommandRunner runs one command and returns its standard output.
type CommandRunner interface {
	Run(name string, args ...string) (stdout []byte, err error)
}

// execRunner runs real processes with a timeout and no stdin.
type execRunner struct{}

func (execRunner) Run(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = nil
	// A grandchild (the py launcher's python) holding stdout open must not outlive the timeout.
	cmd.WaitDelay = 2 * time.Second
	return cmd.Output()
}

func (a *App) runner() CommandRunner {
	if a.Runner != nil {
		return a.Runner
	}
	return execRunner{}
}

// windowsChecks run only when the App's GOOS is windows; they are not in the global list.
var windowsChecks []registeredCheck

const gitBashMissing = "not found (looked for bash.exe in Git for Windows' usual locations and on PATH); planning-guard denies .plans store commands sent through PowerShell or cmd, so install Git for Windows: `winget install --id Git.Git -e` or https://git-scm.com/download/win"

const sqliteMissing = "none of sqlite3, python3, python or py -3 runs SELECT 1 (python3 may be the Microsoft Store stub); the planning store commands need one: install Python 3.12 or later (`winget install --id Python.Python.3.12 -e` or https://www.python.org/downloads/windows/) or sqlite3 (`winget install --id SQLite.SQLite -e`)"

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// findGitBash returns the first Git Bash path found, or "".
func (a *App) findGitBash() string {
	if p := a.getenv("CLAUDE_CODE_GIT_BASH_PATH"); p != "" && isFile(p) {
		return p
	}
	var roots []string
	for _, k := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
		if v := a.getenv(k); v != "" {
			roots = append(roots, v)
		}
	}
	if v := a.getenv("LocalAppData"); v != "" {
		roots = append(roots, filepath.Join(v, "Programs"))
	}
	for _, root := range roots {
		for _, rel := range [][]string{{"Git", "bin", "bash.exe"}, {"Git", "usr", "bin", "bash.exe"}} {
			if p := filepath.Join(append([]string{root}, rel...)...); isFile(p) {
				return p
			}
		}
	}
	if p, err := a.lookPath("bash"); err == nil && p != "" {
		low := strings.ToLower(strings.ReplaceAll(p, "/", `\`))
		if !strings.Contains(low, `\windows\system32\`) && !strings.Contains(low, `\windowsapps\`) {
			return p
		}
	}
	return ""
}

type sqliteProbe struct {
	label string
	name  string
	args  []string
}

var sqliteProbes = []sqliteProbe{
	{"sqlite3", "sqlite3", []string{":memory:", "SELECT 1;"}},
	{"python3 -m sqlite3", "python3", []string{"-m", "sqlite3", ":memory:", "SELECT 1;"}},
	{"python -m sqlite3", "python", []string{"-m", "sqlite3", ":memory:", "SELECT 1;"}},
	{"py -3 -m sqlite3", "py", []string{"-3", "-m", "sqlite3", ":memory:", "SELECT 1;"}},
}

func init() {
	windowsChecks = []registeredCheck{
		{name: "git bash", order: OrderGitBash, fn: func(env DoctorEnv) ([]Check, error) {
			if p := env.App.findGitBash(); p != "" {
				return []Check{{Name: "git bash", OK: true, Detail: "found, " + p}}, nil
			}
			return []Check{{Name: "git bash", OK: false, Detail: gitBashMissing}}, nil
		}},
		{name: "sqlite", order: OrderSQLite, fn: func(env DoctorEnv) ([]Check, error) {
			r := env.App.runner()
			for _, p := range sqliteProbes {
				out, err := r.Run(p.name, p.args...)
				// sqlite3 prints the row as 1, python -m sqlite3 as (1,).
				if row := strings.TrimSpace(string(out)); err == nil && (row == "1" || row == "(1,)") {
					return []Check{{Name: "sqlite", OK: true, Detail: "`" + p.label + "` runs SELECT 1"}}, nil
				}
			}
			return []Check{{Name: "sqlite", OK: false, Detail: sqliteMissing}}, nil
		}},
	}
}
