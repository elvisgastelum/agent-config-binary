package make_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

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

// repoRoot walks up from the working directory to the directory holding go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// requireMake skips the test where the Makefile cannot run.
func requireMake(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the Makefile does not run on windows")
	}
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make not found on PATH")
	}
}

// runMake runs make in the repo root with the given arguments and fails the
// test on a non-zero exit. Output goes to a temp OUT so the repo stays clean.
func runMake(t *testing.T, out string, args ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		// Git Bash's sh must never see backslashes.
		out = filepath.ToSlash(out)
	}
	cmd := exec.Command("make", append([]string{"OUT=" + out}, args...)...)
	cmd.Dir = repoRoot(t)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatalf("make %s: %v\n%s\n%s", strings.Join(args, " "), err, stdout, stderr.String())
	}
	return stderr.String()
}

func buildOut(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "agi-build")
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func requireAlias(t *testing.T, bin, name string) {
	t.Helper()
	link := filepath.Join(bin, name)
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("%s is not a symlink: %v", link, err)
	}
	if target != "agi" {
		t.Fatalf("%s points at %q, want agi", link, target)
	}
}

// requireHardLinks checks that the .exe aliases are the same file as agi.exe.
func requireHardLinks(t *testing.T, bin string) {
	t.Helper()
	agiInfo, err := os.Stat(filepath.Join(bin, "agi.exe"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent-config.exe", "model-ladder.exe"} {
		link := filepath.Join(bin, name)
		info, err := os.Stat(link)
		if err != nil {
			t.Fatalf("%s was not installed: %v", link, err)
		}
		if !os.SameFile(agiInfo, info) {
			t.Fatalf("%s is not a hard link to agi.exe", link)
		}
	}
}

func agiVersion(t *testing.T, binary string) string {
	t.Helper()
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v\n%s", binary, err, out)
	}
	return string(out)
}

func TestInstallAndUninstall(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink install; TestInstallWindowsExe covers Windows")
	}
	requireMake(t)
	out := buildOut(t)
	prefix := t.TempDir()
	bin := filepath.Join(prefix, "bin")

	runMake(t, out, "install", "PREFIX="+prefix, "VERSION=1.2.3")

	agi := filepath.Join(bin, "agi")
	info, err := os.Stat(agi)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("%s is not executable: %v", agi, info.Mode())
	}
	if got := agiVersion(t, agi); !strings.Contains(got, "1.2.3") {
		t.Fatalf("agi --version = %q, want it to contain 1.2.3", got)
	}
	requireAlias(t, bin, "agent-config")
	requireAlias(t, bin, "model-ladder")

	// Installing again replaces the aliases that already point at agi.
	runMake(t, out, "install", "PREFIX="+prefix, "VERSION=1.2.3")
	requireAlias(t, bin, "agent-config")

	other := filepath.Join(bin, "other-tool")
	if err := os.WriteFile(other, []byte("keep"), 0o755); err != nil {
		t.Fatal(err)
	}

	runMake(t, out, "uninstall", "PREFIX="+prefix)
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		if exists(filepath.Join(bin, name)) {
			t.Errorf("%s survived uninstall", name)
		}
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "keep" {
		t.Errorf("unrelated file changed by uninstall: %q, %v", data, err)
	}

	// Nothing is installed now; uninstall still succeeds.
	runMake(t, out, "uninstall", "PREFIX="+prefix)
}

func TestInstallIntoDestdir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink install; TestInstallWindowsExe covers Windows")
	}
	requireMake(t)
	out := buildOut(t)
	dest := t.TempDir()
	bin := filepath.Join(dest, "usr", "local", "bin")
	vars := []string{"PREFIX=/usr/local", "DESTDIR=" + dest, "VERSION=1.2.3"}

	runMake(t, out, append([]string{"install"}, vars...)...)
	agi := filepath.Join(bin, "agi")
	if got := agiVersion(t, agi); !strings.Contains(got, "1.2.3") {
		t.Fatalf("agi --version = %q, want it to contain 1.2.3", got)
	}
	requireAlias(t, bin, "agent-config")
	requireAlias(t, bin, "model-ladder")

	runMake(t, out, append([]string{"uninstall"}, vars...)...)
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		if exists(filepath.Join(bin, name)) {
			t.Errorf("%s survived uninstall", name)
		}
	}
}

func TestForeignAliasIsLeftAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink install; TestInstallWindowsExe covers Windows")
	}
	requireMake(t)
	out := buildOut(t)
	prefix := t.TempDir()
	bin := filepath.Join(prefix, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(bin, "agent-config")
	if err := os.WriteFile(foreign, []byte("#!/bin/sh\necho typescript\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	warning := runMake(t, out, "install", "PREFIX="+prefix, "VERSION=1.2.3")
	if !strings.Contains(warning, "agent-config") || !strings.Contains(warning, "left it in place") {
		t.Errorf("install printed no warning about the foreign alias: %q", warning)
	}
	if !exists(filepath.Join(bin, "agi")) {
		t.Fatal("agi was not installed")
	}
	requireAlias(t, bin, "model-ladder")
	assertForeign(t, foreign)

	runMake(t, out, "uninstall", "PREFIX="+prefix)
	if exists(filepath.Join(bin, "agi")) {
		t.Error("agi survived uninstall")
	}
	assertForeign(t, foreign)
}

func assertForeign(t *testing.T, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("%s was removed: %v", path, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("%s was replaced by a symlink", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "#!/bin/sh\necho typescript\n" {
		t.Fatalf("%s changed: %q, %v", path, data, err)
	}
}

func TestDevVersionBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink install; TestInstallWindowsExe covers Windows")
	}
	requireMake(t)
	out := buildOut(t)
	prefix := t.TempDir()

	runMake(t, out, "install", "PREFIX="+prefix, "VERSION=")

	if got := agiVersion(t, filepath.Join(prefix, "bin", "agi")); !strings.Contains(got, "-dev") {
		t.Fatalf("agi --version = %q, want a -dev version", got)
	}
}

// TestInstallWindowsExe runs the install the way Git Bash on Windows sees it:
// OS=Windows_NT makes the Makefile add the .exe suffix. On Linux and macOS the
// test passes OS=Windows_NT itself; on Windows the variable is already set.
// It follows the docs/windows.md "Exec-form .exe requirement" decision: an
// exec-form hook entry names agi, and Windows resolves it only to agi.exe, so
// the install writes agi.exe and .exe aliases, never a .cmd, .bat or .ps1 shim.
func TestInstallWindowsExe(t *testing.T) {
	if runtime.GOOS != "windows" {
		requireMake(t)
	} else if _, err := exec.LookPath("make"); err != nil {
		t.Skip("make not found on PATH")
	}
	out := buildOut(t)
	prefix := t.TempDir()
	bin := filepath.Join(prefix, "bin")
	makePrefix := prefix
	if runtime.GOOS == "windows" {
		makePrefix = filepath.ToSlash(prefix)
	}

	runMake(t, out, "OS=Windows_NT", "PREFIX="+makePrefix, "VERSION=1.2.3", "install")

	agi := filepath.Join(bin, "agi.exe")
	info, err := os.Stat(agi)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("%s is not a regular file: %v", agi, info.Mode())
	}
	if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		t.Fatalf("%s is not executable: %v", agi, info.Mode())
	}
	if exists(filepath.Join(bin, "agi")) {
		t.Errorf("%s/agi exists; only agi.exe is installed", bin)
	}
	for _, name := range []string{"agi.cmd", "agi.bat", "agi.ps1"} {
		if exists(filepath.Join(bin, name)) {
			t.Errorf("%s was installed; the entry point is agi.exe only", name)
		}
	}
	requireHardLinks(t, bin)
	if got := agiVersion(t, agi); !strings.Contains(got, "1.2.3") {
		t.Fatalf("agi.exe --version = %q, want it to contain 1.2.3", got)
	}

	// Installing again replaces the aliases and keeps them linked to the new
	// agi.exe, without the foreign-alias warning.
	warning := runMake(t, out, "OS=Windows_NT", "PREFIX="+makePrefix, "VERSION=1.2.3", "install")
	if strings.Contains(warning, "not a link") {
		t.Errorf("reinstall warned about an alias: %q", warning)
	}
	requireHardLinks(t, bin)

	// Exec-form resolution: Windows finds agi through PATHEXT, so bare agi
	// resolves to agi.exe. Elsewhere there is no PATHEXT, so look up agi.exe.
	origPath := osPath()
	t.Setenv("PATH", bin)
	if runtime.GOOS == "windows" {
		found, err := exec.LookPath("agi")
		if err != nil {
			t.Fatalf("LookPath(agi): %v", err)
		}
		if !strings.EqualFold(found, agi) {
			t.Fatalf("LookPath(agi) = %q, want %q", found, agi)
		}
		cmd := exec.Command("agi", "--version")
		cmd.Env = append(paths.FromOS().Environ(), "PATH="+bin)
		got, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(got), "1.2.3") {
			t.Fatalf("agi --version = %q, %v", got, err)
		}
	} else {
		found, err := exec.LookPath("agi.exe")
		if err != nil {
			t.Fatalf("LookPath(agi.exe): %v", err)
		}
		if filepath.Dir(found) != bin {
			t.Fatalf("LookPath(agi.exe) = %q, want it inside %s", found, bin)
		}
	}

	// make must be findable again for the uninstall.
	t.Setenv("PATH", origPath)
	runMake(t, out, "OS=Windows_NT", "PREFIX="+makePrefix, "uninstall")
	for _, name := range []string{"agi.exe", "agent-config.exe", "model-ladder.exe"} {
		if exists(filepath.Join(bin, name)) {
			t.Errorf("%s survived uninstall", name)
		}
	}
}
