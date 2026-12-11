package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// exe is the executable suffix of this OS: go build -o and exec need it on Windows.
func exe() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

const versionVar = "github.com/elvisgastelum/agent-config/internal/version.Version"

func build(t *testing.T, dest string, args ...string) {
	t.Helper()
	cmdArgs := append([]string{"build"}, args...)
	cmdArgs = append(cmdArgs, "-o", dest, ".")
	if out, err := exec.Command("go", cmdArgs...).CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
}

func versionOf(t *testing.T, bin string) string {
	t.Helper()
	out, err := exec.Command(bin, "--version").Output()
	if err != nil {
		t.Fatalf("%s --version: %v", bin, err)
	}
	return string(out)
}

func TestVersionBinaries(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	dir := t.TempDir()
	agi := filepath.Join(dir, "agi"+exe())
	build(t, agi, "-ldflags", "-X "+versionVar+"=1.2.3")
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		bin := filepath.Join(dir, name+exe())
		if name != "agi" {
			if err := os.Symlink(agi, bin); err != nil {
				t.Fatal(err)
			}
		}
		if got := versionOf(t, bin); got != "1.2.3\n" {
			t.Errorf("%s --version = %q", name, got)
		}
	}
}

func TestDevVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds binaries")
	}
	bin := filepath.Join(t.TempDir(), "agi"+exe())
	build(t, bin)
	if got := versionOf(t, bin); got != "0.30.0-dev\n" {
		t.Errorf("dev --version = %q", got)
	}
}
