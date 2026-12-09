package make_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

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

func agiVersion(t *testing.T, binary string) string {
	t.Helper()
	out, err := exec.Command(binary, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("%s --version: %v\n%s", binary, err, out)
	}
	return string(out)
}

func TestInstallAndUninstall(t *testing.T) {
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
	requireMake(t)
	out := buildOut(t)
	prefix := t.TempDir()

	runMake(t, out, "install", "PREFIX="+prefix, "VERSION=")

	if got := agiVersion(t, filepath.Join(prefix, "bin", "agi")); !strings.Contains(got, "-dev") {
		t.Fatalf("agi --version = %q, want a -dev version", got)
	}
}
