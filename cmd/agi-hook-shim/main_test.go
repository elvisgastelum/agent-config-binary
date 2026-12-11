package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
)

func TestMain(m *testing.M) {
	if os.Getenv("AGI_HOOK_SHIM_TEST_CHILD") == "1" {
		for _, a := range os.Args[1:] {
			os.Stdout.WriteString("arg:" + a + "\n")
		}
		os.Stdout.WriteString("env:" + os.Getenv("AGI_HOOK_SHIM") + "\n")
		os.Exit(childExit())
	}
	os.Unsetenv("AGI_HOOK_SHIM")
	os.Exit(m.Run())
}

// childExit is the fake agi body after the argument lines: it copies stdin to stdout, writes
// to stderr and returns the requested exit code.
func childExit() int {
	var in bytes.Buffer
	_, _ = in.ReadFrom(os.Stdin)
	os.Stdout.Write(in.Bytes())
	os.Stderr.WriteString("child-stderr\n")
	n, _ := strconv.Atoi(os.Getenv("AGI_HOOK_SHIM_TEST_EXIT"))
	return n
}

func fakeAgi(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// launcherDir makes a directory holding agi.target (when content is not nil) and returns the
// path of a launcher exe beside it; the exe file need not exist.
func launcherDir(t *testing.T, content []byte) string {
	t.Helper()
	dir := t.TempDir()
	if content != nil {
		if err := os.WriteFile(filepath.Join(dir, targetName), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return filepath.Join(dir, "agi.exe")
}

func runShim(exe string, args []string, stdin string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(exe, args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestPresent(t *testing.T) {
	for _, want := range []int{0, 2, 7} {
		t.Run(strconv.Itoa(want), func(t *testing.T) {
			t.Setenv("AGI_HOOK_SHIM_TEST_CHILD", "1")
			t.Setenv("AGI_HOOK_SHIM_TEST_EXIT", strconv.Itoa(want))
			exe := launcherDir(t, []byte(fakeAgi(t)+"\n"))
			code, out, errs := runShim(exe, []string{"hook", "pre tool", `a"b`, ""}, "payload\n")
			if code != want {
				t.Errorf("code = %d, want %d", code, want)
			}
			wantOut := "arg:hook\narg:pre tool\narg:a\"b\narg:\nenv:1\npayload\n"
			if out != wantOut {
				t.Errorf("stdout = %q, want %q", out, wantOut)
			}
			if errs != "child-stderr\n" {
				t.Errorf("stderr = %q", errs)
			}
		})
	}
}

func TestTargetVariants(t *testing.T) {
	t.Setenv("AGI_HOOK_SHIM_TEST_CHILD", "1")
	t.Setenv("AGI_HOOK_SHIM_TEST_EXIT", "0")
	p := fakeAgi(t)
	for name, content := range map[string]string{
		"plain": p,
		"lf":    p + "\n",
		"crlf":  p + "\r\n",
		"bom":   "\ufeff" + p + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			code, out, errs := runShim(launcherDir(t, []byte(content)), []string{"x"}, "")
			if code != 0 || !strings.Contains(out, "arg:x\n") || errs != "child-stderr\n" {
				t.Errorf("code=%d out=%q err=%q", code, out, errs)
			}
		})
	}
}

func TestNotFound(t *testing.T) {
	const secret = "SECRET-TOKEN-123"
	dirTarget := t.TempDir()
	cases := map[string][]byte{
		"missing":      nil,
		"empty":        {},
		"newline":      []byte("\n"),
		"two lines":    []byte(secret + "\n" + secret + "\n"),
		"relative":     []byte("agi.exe\n"),
		"relative key": []byte(secret + "\n"),
		"nonexistent":  []byte(filepath.Join(dirTarget, secret, "agi") + "\n"),
		"directory":    []byte(dirTarget + "\n"),
	}
	check := func(t *testing.T, exe string) {
		t.Helper()
		code, out, errs := runShim(exe, []string{"hook"}, "")
		if code != 2 || out != "" || errs != notFound+"\n" {
			t.Errorf("code=%d out=%q err=%q", code, out, errs)
		}
		if strings.Contains(errs, secret) {
			t.Errorf("stderr leaks target: %q", errs)
		}
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) { check(t, launcherDir(t, content)) })
	}
	t.Run("target is a directory", func(t *testing.T) {
		exe := launcherDir(t, nil)
		if err := os.Mkdir(filepath.Join(filepath.Dir(exe), targetName), 0o755); err != nil {
			t.Fatal(err)
		}
		check(t, exe)
	})
}

func TestReentered(t *testing.T) {
	t.Run("env", func(t *testing.T) {
		t.Setenv("AGI_HOOK_SHIM", "1")
		t.Setenv("AGI_HOOK_SHIM_TEST_CHILD", "1")
		code, out, errs := runShim(launcherDir(t, []byte(fakeAgi(t)+"\n")), nil, "")
		if code != 2 || out != "" || errs != reentered+"\n" {
			t.Errorf("code=%d out=%q err=%q", code, out, errs)
		}
	})
	t.Run("self", func(t *testing.T) {
		exe := launcherDir(t, nil)
		if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(exe), targetName), []byte(exe+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out, errs := runShim(exe, nil, "")
		if code != 2 || out != "" || errs != reentered+"\n" {
			t.Errorf("code=%d out=%q err=%q", code, out, errs)
		}
	})
}

func TestParity(t *testing.T) {
	if targetName != hookcmd.ShimTargetName {
		t.Errorf("targetName = %q", targetName)
	}
	if shimEnv != hookcmd.ShimEnv {
		t.Errorf("shimEnv = %q", shimEnv)
	}
	want := "agi: not found; install it from Git Bash with: " + hookcmd.WindowsInstallCommand + " (" + hookcmd.InstallURL + ")"
	if notFound != want {
		t.Errorf("notFound = %q, want %q", notFound, want)
	}
	abs := "/usr/local/bin/agi"
	if runtime.GOOS == "windows" {
		abs = `C:\Users\x\agi.exe`
	}
	inputs := []string{
		abs, abs + "\n", abs + "\r\n", "\ufeff" + abs + "\n", "", "\n",
		abs + "\n" + abs, "agi.exe", `C:\x\agi.exe`, `C:/x/agi.exe`,
		`\\srv\share\agi.exe`, `\\srv\`, "/usr/bin/agi",
	}
	for _, in := range inputs {
		got, gerr := parseTarget([]byte(in))
		ref, rerr := hookcmd.ParseShimTarget([]byte(in))
		if got != ref || (gerr == nil) != (rerr == nil) {
			t.Errorf("parseTarget(%q) = %q, %v; hookcmd = %q, %v", in, got, gerr, ref, rerr)
		}
	}
}

func TestBuiltLauncher(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the launcher")
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "agi"+suffix)
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, targetName), []byte(fakeAgi(t)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runBin := func() (int, string, string) {
		cmd := exec.Command(bin, "hook", "x")
		cmd.Env = append(os.Environ(), "AGI_HOOK_SHIM_TEST_CHILD=1", "AGI_HOOK_SHIM_TEST_EXIT=3")
		cmd.Stdin = strings.NewReader("in")
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, out.String(), errb.String()
	}
	code, out, errs := runBin()
	if code != 3 || !strings.Contains(out, "arg:hook") || !strings.Contains(out, "in") || errs != "child-stderr\n" {
		t.Errorf("code=%d out=%q err=%q", code, out, errs)
	}
	if err := os.Remove(filepath.Join(dir, targetName)); err != nil {
		t.Fatal(err)
	}
	code, _, errs = runBin()
	if code != 2 || errs != notFound+"\n" {
		t.Errorf("code=%d err=%q", code, errs)
	}
}

func TestStdlibOnly(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	if got := strings.TrimSpace(string(out)); got != "github.com/elvisgastelum/agent-config/cmd/agi-hook-shim" {
		t.Errorf("non-stdlib deps: %q", got)
	}
}
