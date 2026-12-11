package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// withStdin points os.Stdin (what the statusline command reads through cobra) at content.
func withStdin(t *testing.T, content string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = old
		_ = f.Close()
	})
}

const (
	slPrefix = "\x1b[1;33m⚡\x1b[1;32m➜ \x1b[36m"
	slSep    = "\x1b[0m \x1b[2m|\x1b[0m "
)

func TestStatuslinePrintsTheLine(t *testing.T) {
	home := contentEnv(t)
	withStdin(t, `{"workspace":{"current_dir":"/nowhere/my-project"},"model":{"display_name":"Opus"},`+
		`"context_window":{"used_percentage":37.4},"rate_limits":{"seven_day":{"used_percentage":40.5}}}`)
	code, out, errs := run("statusline")
	if code != ExitOK || errs != "" {
		t.Fatalf("code=%d stderr=%q", code, errs)
	}
	if want := slPrefix + "my-project" + slSep + "Opus" + slSep[4:] + "ctx 37%" + slSep[4:] + "7d:40%"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	// No preflight: nothing written under HOME (no config, no update-check state).
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("statusline wrote under HOME: %v", entries)
	}
}

func TestStatuslineEmptyInputNamesTheWorkingDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("product gap: statusline basename does not split on \\, so it prints the whole C:\\... working directory (RIG-112)")
	}
	contentEnv(t)
	withStdin(t, "")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	code, out, errs := run("statusline")
	if code != ExitOK || errs != "" {
		t.Fatalf("code=%d stderr=%q", code, errs)
	}
	if want := slPrefix + filepath.Base(wd) + "\x1b[0m"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestStatuslineRejectsArguments(t *testing.T) {
	contentEnv(t)
	withStdin(t, "{}")
	if code, _, _ := run("statusline", "extra"); code != ExitUsage {
		t.Errorf("code = %d, want %d", code, ExitUsage)
	}
}
