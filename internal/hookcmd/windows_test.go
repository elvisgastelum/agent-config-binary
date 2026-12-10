package hookcmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

func TestProjectEntriesAreOneFormOnEveryOS(t *testing.T) {
	p, _, home := testEnv(t)
	settings := filepath.Join(home, "s.json")
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		var first []byte
		for _, os := range []string{"linux", "darwin", "windows"} {
			setGoos(t, os)
			op := Hook{Runtime: "claude", Settings: settings, Event: event, Name: "pre-tool-guard", Scope: ScopeProject}.Op(p)
			data, err := json.Marshal(op)
			if err != nil {
				t.Fatal(err)
			}
			if first == nil {
				first = data
			} else if !bytes.Equal(first, data) {
				t.Errorf("%s %s: %s differs from %s", event, os, data, first)
			}
			want := ""
			if event == "PreToolUse" {
				want = "block"
			}
			if op.Command != "agi" || strings.Join(op.Args, " ") != "hook pre-tool-guard" || op.OnFailure != want {
				t.Errorf("%s %s: op = %+v", event, os, op)
			}
		}
	}
}

func TestNoEntryUsesProjectDirOrShell(t *testing.T) {
	p, _, home := testEnv(t)
	settings := filepath.Join(home, "s.json")
	for _, os := range []string{"linux", "darwin", "windows"} {
		setGoos(t, os)
		for _, scope := range []Scope{ScopeUser, ScopeProject} {
			op := Hook{Runtime: "claude", Settings: settings, Event: "PreToolUse", Name: "x", Scope: scope}.Op(p)
			data, err := json.Marshal(op)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(data), "${CLAUDE_PROJECT_DIR}") || strings.Contains(strings.ToLower(string(data)), `"shell"`) {
				t.Errorf("%s scope %d: %s", os, scope, data)
			}
			if strings.Contains(op.Command, "CLAUDE_PROJECT_DIR") {
				t.Errorf("command = %q", op.Command)
			}
		}
	}
}

func TestWindowsUserCommandIsExeUnderSpacedHome(t *testing.T) {
	setGoos(t, "windows")
	home := filepath.Join(t.TempDir(), "Jane Doe")
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	op := Hook{Runtime: "claude", Settings: filepath.Join(home, "s.json"), Event: "PreToolUse", Name: "x", Scope: ScopeUser}.Op(p)
	if op.Command != ShimPath(p) || !strings.HasSuffix(op.Command, "agi.exe") || !strings.Contains(op.Command, "Jane Doe") {
		t.Errorf("command = %q", op.Command)
	}
}

func TestReconcilePlanOnWindowsReturnsErrWindowsShim(t *testing.T) {
	p, e, home := testEnv(t)
	hook := userHook(filepath.Join(home, ".claude", "settings.json"), "PreToolUse", "guard", hookItem("a")).Op(p)
	pl, err := e.PlanOp(hook, nil)
	if err != nil {
		t.Fatal(err)
	}
	setGoos(t, "windows")
	hook = userHook(filepath.Join(home, ".claude", "settings.json"), "PreToolUse", "guard", hookItem("a")).Op(p)
	pl.Op = hook
	got, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
	if !errors.Is(err, ErrWindowsShim) {
		t.Fatalf("err = %v", err)
	}
	hasHook := false
	for _, g := range got {
		if g.Op.Kind == manifest.KindJSONHook {
			hasHook = true
		}
		if g.Op.Kind == manifest.KindFile && g.Op.Path == ShimPath(p) {
			t.Errorf("plan holds a file op at the shim path: %+v", g.Op)
		}
	}
	if !hasHook {
		t.Errorf("plan lost the hook op: %+v", got)
	}
}

func TestNotFoundLine(t *testing.T) {
	setGoos(t, "windows")
	want := "agi: not found; install it from Git Bash with: " + WindowsInstallCommand + " (" + InstallURL + ")"
	if got := NotFoundLine(); got != want {
		t.Errorf("windows = %q", got)
	}
	for _, os := range []string{"linux", "darwin"} {
		setGoos(t, os)
		want := "agi: not found; install it with: " + InstallCommand + " (" + InstallURL + ")"
		if got := NotFoundLine(); got != want {
			t.Errorf("%s = %q", os, got)
		}
		if !strings.Contains(ShimScript("/s/agi", nil), shQuote(want)) {
			t.Errorf("%s: shim does not print the line", os)
		}
	}
}

func TestShimTargetPathAndContent(t *testing.T) {
	p, _, _ := testEnv(t)
	if got, want := ShimTargetPath(p), filepath.Join(p.DataDir(), "bin", "agi.target"); got != want {
		t.Errorf("path = %q, want %q", got, want)
	}
	if got := ShimTargetContent(`C:\a b\agi.exe`); got != "C:\\a b\\agi.exe\n" {
		t.Errorf("content = %q", got)
	}
}

func TestParseShimTarget(t *testing.T) {
	const win = `C:\Users\Jane Doe\bin\agi.exe`
	cases := []struct {
		name string
		goos string
		in   string
		want string
		fail bool
	}{
		{"lf", "linux", "/usr/bin/agi\n", "/usr/bin/agi", false},
		{"crlf", "linux", "/usr/bin/agi\r\n", "/usr/bin/agi", false},
		{"no newline", "linux", "/usr/bin/agi", "/usr/bin/agi", false},
		{"bom", "linux", "\xef\xbb\xbf/usr/bin/agi\n", "/usr/bin/agi", false},
		{"empty", "linux", "", "", true},
		{"only newline", "linux", "\n", "", true},
		{"two lines", "linux", "/a/agi\n/b/agi\n", "", true},
		{"stray cr", "linux", "/a/agi\r\r\n", "", true},
		{"relative", "linux", "bin/agi\n", "", true},
		{"drive path is relative on linux", "linux", "C:\\x\n", "", true},
		{"windows drive", "windows", win + "\r\n", win, false},
		{"windows drive bom", "windows", "\xef\xbb\xbf" + win + "\r\n", win, false},
		{"windows drive forward slash", "windows", "C:/Users/x/agi.exe\n", "C:/Users/x/agi.exe", false},
		{"windows unc", "windows", "\\\\server\\share\\agi.exe\n", `\\server\share\agi.exe`, false},
		{"windows unc without share", "windows", "\\\\server\n", "", true},
		{"windows drive without slash", "windows", "C:agi.exe\n", "", true},
		{"windows relative", "windows", "bin\\agi.exe\n", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			setGoos(t, c.goos)
			got, err := ParseShimTarget([]byte(c.in))
			if c.fail != (err != nil) || got != c.want {
				t.Errorf("got %q, %v; want %q fail=%v", got, err, c.want, c.fail)
			}
		})
	}
}

// fakeAgiBin copies the test binary to <tmp>/dir with space/bin/agi[.exe] and returns that
// bin dir. Run it with HOOKCMD_FAKE_AGI=1 and it acts as agi.
func fakeAgiBin(t *testing.T) string {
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
	bin := filepath.Join(t.TempDir(), "dir with space", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	name := "agi"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	dst, err := os.OpenFile(filepath.Join(bin, name), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(dst, src); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// exitCode runs cmd and returns its exit code; any other failure is fatal.
func exitCode(t *testing.T, cmd *exec.Cmd) (string, int) {
	t.Helper()
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return out.String(), ee.ExitCode()
	}
	if err != nil {
		t.Fatalf("%v: %v", cmd.Args, err)
	}
	return out.String(), 0
}

// osPath returns PATH from the process environment, matching the key case-insensitively
// because Windows may spell it "Path".
func osPath() string {
	for _, kv := range paths.FromOS().Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "PATH") {
			return v
		}
	}
	return ""
}

func TestExecFormSpawn(t *testing.T) {
	bin := fakeAgiBin(t)
	t.Setenv("PATH", bin)
	// Exec form: resolve the command on PATH and start it with the args, no shell.
	path, err := exec.LookPath(ProjectCommand)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []int{0, 2} {
		cmd := exec.Command(path, Args("pre-tool-guard")...)
		cmd.Env = append(paths.FromOS().Environ(), "HOOKCMD_FAKE_AGI=1", "HOOKCMD_FAKE_AGI_EXIT="+strconv.Itoa(code))
		cmd.Stdin = strings.NewReader("{}")
		out, got := exitCode(t, cmd)
		if strings.TrimSpace(out) != "hook pre-tool-guard" || got != code {
			t.Errorf("exit %d: stdout %q code %d", code, out, got)
		}
	}

	t.Setenv("PATH", t.TempDir())
	if _, err := exec.LookPath(ProjectCommand); !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("missing agi: err = %v, want exec.ErrNotFound", err)
	}
}

// gitBash is Git for Windows' bash.exe, or "" when it is not installed. It does not use
// LookPath("bash"), which can find WSL's System32\bash.exe.
func gitBash() string {
	if p := paths.FromOS().Var("CLAUDE_CODE_GIT_BASH_PATH"); p != "" {
		return p
	}
	const std = `C:\Program Files\Git\bin\bash.exe`
	if _, err := os.Stat(std); err == nil {
		return std
	}
	return ""
}

func TestWindowsShellsRunAgiFromPath(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows shells")
	}
	bin := fakeAgiBin(t)
	shells := map[string][]string{}
	if bash := gitBash(); bash != "" {
		shells["git bash"] = []string{bash, "-c", "agi hook pre-tool-guard"}
	}
	shells["powershell"] = []string{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; agi hook pre-tool-guard; exit $LASTEXITCODE"}
	run := func(t *testing.T, argv []string, pathEnv string, exit int) (string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env = append(paths.FromOS().Environ(), "PATH="+pathEnv, "HOOKCMD_FAKE_AGI=1", "HOOKCMD_FAKE_AGI_EXIT="+strconv.Itoa(exit))
		return exitCode(t, cmd)
	}
	for name, argv := range shells {
		t.Run(name, func(t *testing.T) {
			withAgi := bin + string(os.PathListSeparator) + osPath()
			for _, code := range []int{0, 2} {
				out, got := run(t, argv, withAgi, code)
				if !strings.Contains(out, "hook pre-tool-guard") || got != code {
					t.Errorf("exit %d: stdout %q code %d", code, out, got)
				}
			}
			if _, err := exec.LookPath("agi"); err == nil {
				t.Skip("an agi is already on PATH")
			}
			if _, got := run(t, argv, osPath(), 0); got == 0 {
				t.Error("agi absent from PATH exited 0")
			}
		})
	}
}
