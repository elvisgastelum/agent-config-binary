package homebrew_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

const tapName = "local/rig57test"

func repoPath(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", ".."}, parts...)...)
}

// distDir is the GoReleaser dist directory of a snapshot build.
func distDir() string { return repoPath("dist") }

// caskPath returns where GoReleaser renders the cask: the dist's
// homebrew/Casks/agent-config.rb.
func caskPath() string {
	return filepath.Join(distDir(), "homebrew", "Casks", "agent-config.rb")
}

// pointCaskAtServer rewrites every GitHub URL in the cask to the release
// server at base (no trailing slash), which serves the same path layout.
func pointCaskAtServer(cask, base string) string {
	return strings.ReplaceAll(cask, "https://github.com/", strings.TrimRight(base, "/")+"/")
}

var downloadTag = regexp.MustCompile(`/releases/download/[^/"]+/`)

// useServerTag points every release download in the cask at tag. A snapshot
// cask names a placeholder tag (v0.0.0) while the release server serves
// "v" + the snapshot version, so the tag has to match before brew downloads.
func useServerTag(cask, tag string) string {
	return downloadTag.ReplaceAllLiteralString(cask, "/releases/download/"+tag+"/")
}

func TestUseServerTag(t *testing.T) {
	in := `url "http://h/o/r/releases/download/v0.0.0/a_#{version}.tar.gz"` + "\n" +
		`url "http://h/o/r/releases/download/v0.0.0/b_#{version}.tar.gz"`
	want := `url "http://h/o/r/releases/download/v1.2.3-0.snapshot+abc/a_#{version}.tar.gz"` + "\n" +
		`url "http://h/o/r/releases/download/v1.2.3-0.snapshot+abc/b_#{version}.tar.gz"`
	if got := useServerTag(in, "v1.2.3-0.snapshot+abc"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPointCaskAtServer(t *testing.T) {
	const base = "http://127.0.0.1:4321"
	tests := []struct {
		name string
		base string
		in   string
		want string
	}{
		{
			name: "url line",
			base: base,
			in:   `url "https://github.com/o/r/releases/download/v1/agent-config_1_darwin_arm64.tar.gz"`,
			want: `url "http://127.0.0.1:4321/o/r/releases/download/v1/agent-config_1_darwin_arm64.tar.gz"`,
		},
		{
			name: "homepage line is rewritten too",
			base: base,
			in:   `homepage "https://github.com/o/r"`,
			want: `homepage "http://127.0.0.1:4321/o/r"`,
		},
		{
			name: "trailing slash on base is not doubled",
			base: base + "/",
			in:   `url "https://github.com/o/r/x"`,
			want: `url "http://127.0.0.1:4321/o/r/x"`,
		},
		{
			name: "other text is untouched",
			base: base,
			in:   `binary "agi"` + "\n" + `url "https://example.com/a"`,
			want: `binary "agi"` + "\n" + `url "https://example.com/a"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pointCaskAtServer(tt.in, tt.base)
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			for _, line := range strings.Split(got, "\n") {
				if strings.Contains(line, `url "`) && strings.Contains(line, "github.com") {
					t.Errorf("url line still points at github.com: %q", line)
				}
			}
			if strings.Contains(got, "//o/") || strings.Contains(got, "4321//") {
				t.Errorf("doubled slash in %q", got)
			}
		})
	}
}

// readCask reads the rendered cask or skips when it has not been built.
func readCask(t *testing.T) string {
	t.Helper()
	path := caskPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("no rendered cask at %s: run `goreleaser release --snapshot --clean --skip=sign` first", path)
	}
	if err != nil {
		t.Fatalf("read cask: %v", err)
	}
	return string(data)
}

func TestRenderedCask(t *testing.T) {
	cask := readCask(t)
	for _, want := range []string{
		`cask "agent-config" do`,
		`binary "agi"`,
		"com.apple.quarantine",
		"xattr",
		"on_arm",
		"on_intel",
	} {
		if !strings.Contains(cask, want) {
			t.Errorf("cask lacks %q", want)
		}
	}
	urls := 0
	for _, line := range strings.Split(cask, "\n") {
		if !strings.Contains(strings.TrimSpace(line), `url "`) {
			continue
		}
		urls++
		if !strings.Contains(line, "/releases/download/") {
			t.Errorf("url line lacks /releases/download/: %q", line)
		}
	}
	if urls == 0 {
		t.Error(`cask has no url " line`)
	}
}

// brew runs brew (packages.yml sets the HOMEBREW_NO_* variables) and fails the test with the
// combined output on error.
func brew(t *testing.T, args ...string) string {
	t.Helper()
	out, err := runBrew(args...)
	if err != nil {
		t.Fatalf("brew %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(out)
}

func runBrew(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "brew", args...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

// installSnapshotCask installs the rendered cask from a throwaway tap, served by
// the release server, and removes it when the test ends. It returns the cask
// version and the output of `brew install --cask`.
func installSnapshotCask(t *testing.T) (version, installOut string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("brew cask install runs on macOS only")
	}
	if _, err := exec.LookPath("brew"); err != nil {
		t.Skip("brew not found on PATH")
	}
	cask := readCask(t)
	srv := releaseserver.StartT(t, releaseserver.Options{Dir: distDir()})
	base := srv.URL

	m := regexp.MustCompile(`(?m)^\s*version "([^"]+)"`).FindStringSubmatch(cask)
	if m == nil {
		t.Fatal(`cask has no version "..." line`)
	}
	version = m[1]

	brew(t, "tap-new", "--no-git", tapName)
	t.Cleanup(func() {
		_, _ = runBrew("uninstall", "--cask", "--force", tapName+"/agent-config")
		_, _ = runBrew("untap", "--force", tapName)
	})

	repo := brew(t, "--repository", tapName)
	dest := filepath.Join(repo, "Casks", "agent-config.rb")
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte(useServerTag(pointCaskAtServer(cask, base), srv.Release.Tag)), 0o644); err != nil {
		t.Fatalf("write cask: %v", err)
	}

	// Newer Homebrew may ask to trust a tap cask; older versions lack the command.
	_, _ = runBrew("trust", "--cask", tapName+"/agent-config")
	installOut = brew(t, "install", "--cask", tapName+"/agent-config")
	return version, installOut
}

func TestBrewInstallsSnapshotCask(t *testing.T) {
	version, _ := installSnapshotCask(t)

	agi := filepath.Join(brew(t, "--prefix"), "bin", "agi")
	out, err := exec.Command(agi, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("agi --version: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), version) {
		t.Errorf("agi --version = %q, want it to contain %q", strings.TrimSpace(string(out)), version)
	}

	// Homebrew quarantines cask downloads and the cask's post-install hook
	// removes the attribute from the agi binary only (the rest of the staged
	// files, LICENSE and README.md, keep it, which does not affect running agi).
	// This cannot prove Homebrew set it first on a localhost download, only that
	// none is left on the binary Gatekeeper would check; the published cask gets
	// the real check at RIG-76.
	binary, err := filepath.EvalSymlinks(agi)
	if err != nil {
		t.Fatalf("resolve %s: %v", agi, err)
	}
	xattrOut, err := exec.Command("xattr", "-l", binary).CombinedOutput()
	if err != nil {
		t.Fatalf("xattr -l %s: %v\n%s", binary, err, xattrOut)
	}
	if strings.Contains(string(xattrOut), "com.apple.quarantine") {
		t.Errorf("quarantine attribute left on the installed binary %s:\n%s", binary, xattrOut)
	}
}
