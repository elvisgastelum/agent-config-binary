package hookcmd

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// copyFakeAgi copies the test binary to dir/agi.exe and returns that path. Run it with
// HOOKCMD_FAKE_AGI=1 and it acts as agi.
func copyFakeAgi(t *testing.T, dir string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(self)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "agi.exe")
	dst, err := os.OpenFile(exe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	return exe
}

func TestStatusLineCommandRunsInWindowsShells(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows shells")
	}
	setGoos(t, "windows")

	type shell struct {
		name string
		argv func(cmdline string) []string
		bash bool
	}
	var shells []shell
	if bash := gitBash(); bash != "" {
		shells = append(shells, shell{"git bash", func(c string) []string { return []string{bash, "-c", c} }, true})
	} else if paths.FromOS().Var("CI") != "" {
		t.Fatal("Git Bash not found; the quoted statusLine form needs it")
	} else {
		t.Skip("Git Bash not found")
	}
	ps := func(exe string) shell {
		return shell{exe, func(c string) []string { return []string{exe, "-NoProfile", "-NonInteractive", "-Command", c} }, false}
	}
	shells = append(shells, ps("powershell.exe"))
	if _, err := exec.LookPath("pwsh"); err == nil {
		shells = append(shells, ps("pwsh"))
	}

	run := func(t *testing.T, argv []string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(paths.FromOS().Environ(), "HOOKCMD_FAKE_AGI=1")
		cmd.Stdin = strings.NewReader("{}")
		out, code := exitCode(t, cmd)
		if strings.TrimSpace(out) != StatusLineArg || code != 0 {
			t.Errorf("%q: stdout %q, exit %d", argv, out, code)
		}
	}

	root := t.TempDir()
	cases := []struct {
		name  string
		plain bool
	}{
		{"plain", true},
		{"with space", false},
		{"o'quote", false},
		{"paren(x)", false},
		{"Program Files (x86)", false},
	}
	var spaceExe string
	for _, c := range cases {
		exe := copyFakeAgi(t, filepath.Join(root, c.name))
		if c.name == "with space" {
			spaceExe = exe
		}
		t.Run(c.name, func(t *testing.T) {
			cmdline := StatusLineCommand(exe)
			if got := plainShellWord(strings.ReplaceAll(exe, `\`, "/")); got != c.plain {
				t.Fatalf("plainShellWord(%q) = %v, want %v", exe, got, c.plain)
			}
			for _, sh := range shells {
				if !c.plain && !sh.bash {
					t.Logf("%s: skipped, the quoted form is Git Bash only: %s", sh.name, cmdline)
					continue
				}
				t.Run(sh.name, func(t *testing.T) { run(t, sh.argv(cmdline)) })
			}
		})
	}

	t.Run("unc admin share", func(t *testing.T) {
		if len(spaceExe) < 3 || spaceExe[1] != ':' {
			t.Skipf("not a drive path: %s", spaceExe)
		}
		unc := `\\localhost\` + spaceExe[:1] + `$` + spaceExe[2:]
		if _, err := os.Stat(unc); err != nil {
			t.Skipf("admin share unavailable: %v", err)
		}
		cmdline := StatusLineCommand(unc)
		for _, sh := range shells {
			if sh.bash {
				t.Run(sh.name, func(t *testing.T) { run(t, sh.argv(cmdline)) })
			}
		}
	})
}
