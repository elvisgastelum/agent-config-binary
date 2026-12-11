// Package scoop_test checks the Scoop manifest GoReleaser renders into
// dist/scoop/agent-config.json.
//
// The CI job is `scoop` in .github/workflows/packages.yml: it runs on
// windows-latest with Scoop installed by the official installer, builds a
// snapshot, and runs this package with -scoop-install. That installs the
// rewritten snapshot manifest from a local file against the release server and
// checks the shims, the hook launcher and agi.target that post_install writes.
//
// Installing from the published bucket on the stable 0.30.0 release is left to
// the retire gate (RIG-76).
package scoop_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

// The repository reads no environment outside internal/paths, so the install
// test is opted in with a test flag instead.
//
// runInstall opts in to the Scoop install test: it installs and uninstalls a
// Scoop app on the machine, so a plain `go test ./...` never runs it.
var runInstall = flag.Bool("scoop-install", false, "install the rendered manifest with Scoop (Windows only; changes the Scoop apps)")

func repoPath(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", ".."}, parts...)...)
}

// distDir is the GoReleaser dist directory of a snapshot build.
func distDir() string { return repoPath("dist") }

// manifestPath returns where GoReleaser renders the manifest: the dist's
// scoop/agent-config.json.
func manifestPath() string {
	return filepath.Join(distDir(), "scoop", "agent-config.json")
}

// pointManifestAtServer rewrites architecture.*.url in the manifest to the
// release server at base (no trailing slash) under tag, keeping each zip's file
// name. The server serves the same path layout as GitHub and a snapshot
// manifest names a placeholder tag, so both the host and the tag change. Every
// other field (hash, bin, post_install, ...) is kept.
func pointManifestAtServer(manifest []byte, base, tag string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(manifest, &doc); err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	arch, _ := doc["architecture"].(map[string]any)
	if len(arch) == 0 {
		return nil, errors.New("manifest has no architecture")
	}
	for name, v := range arch {
		entry, _ := v.(map[string]any)
		url, _ := entry["url"].(string)
		if url == "" {
			return nil, fmt.Errorf("architecture.%s has no url", name)
		}
		entry["url"] = strings.TrimRight(base, "/") + "/elvisgastelum/agent-config-binary/releases/download/" + tag + "/" + path.Base(url)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode manifest: %w", err)
	}
	return buf.Bytes(), nil
}

func TestPointManifestAtServer(t *testing.T) {
	const in = `{
  "version": "1.2.3",
  "architecture": {
    "64bit": {"url": "https://github.com/o/r/releases/download/v0.0.0/agent-config_1.2.3_windows_amd64.zip", "bin": ["agi-hook-shim.exe", "agi.exe"], "hash": "aa"},
    "arm64": {"url": "https://github.com/o/r/releases/download/v0.0.0/agent-config_1.2.3_windows_arm64.zip", "bin": ["agi-hook-shim.exe", "agi.exe"], "hash": "bb"}
  },
  "license": "MIT",
  "post_install": ["Write-Host 'a<b>&c'", "$dir"]
}`
	const base = "http://127.0.0.1:4321"
	for _, b := range []string{base, base + "/"} {
		out, err := pointManifestAtServer([]byte(in), b, "v1.2.3-0.snapshot+abc")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Version      string `json:"version"`
			License      string `json:"license"`
			PostInstall  []string
			Architecture map[string]struct {
				URL  string   `json:"url"`
				Bin  []string `json:"bin"`
				Hash string   `json:"hash"`
			} `json:"architecture"`
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("output is not JSON: %v\n%s", err, out)
		}
		want := map[string]struct{ url, hash string }{
			"64bit": {base + "/elvisgastelum/agent-config-binary/releases/download/v1.2.3-0.snapshot+abc/agent-config_1.2.3_windows_amd64.zip", "aa"},
			"arm64": {base + "/elvisgastelum/agent-config-binary/releases/download/v1.2.3-0.snapshot+abc/agent-config_1.2.3_windows_arm64.zip", "bb"},
		}
		if len(got.Architecture) != len(want) {
			t.Errorf("architecture = %v, want keys 64bit and arm64", got.Architecture)
		}
		for name, w := range want {
			g := got.Architecture[name]
			if g.URL != w.url {
				t.Errorf("%s url = %q, want %q", name, g.URL, w.url)
			}
			if g.Hash != w.hash {
				t.Errorf("%s hash = %q, want %q", name, g.Hash, w.hash)
			}
			if !slices.Equal(g.Bin, []string{"agi-hook-shim.exe", "agi.exe"}) {
				t.Errorf("%s bin = %v, want it unchanged", name, g.Bin)
			}
			if strings.Contains(g.URL, "4321//") {
				t.Errorf("%s url has a doubled slash: %q", name, g.URL)
			}
		}
		if got.Version != "1.2.3" || got.License != "MIT" {
			t.Errorf("version/license = %q/%q, want them unchanged", got.Version, got.License)
		}
		if !strings.Contains(string(out), `"Write-Host 'a<b>&c'"`) {
			t.Errorf("post_install was altered or HTML-escaped:\n%s", out)
		}
	}
}

func TestPointManifestAtServerRejectsBadInput(t *testing.T) {
	for name, in := range map[string]string{
		"not json":        `{`,
		"no architecture": `{"version":"1"}`,
		"no url":          `{"architecture":{"64bit":{"hash":"aa"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := pointManifestAtServer([]byte(in), "http://h", "v1"); err == nil {
				t.Error("want an error")
			}
		})
	}
}

// readManifest reads the rendered manifest or skips when it has not been built.
func readManifest(t *testing.T) []byte {
	t.Helper()
	p := manifestPath()
	data, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("no rendered manifest at %s: run `goreleaser release --snapshot --clean --skip=sign,publish` first", p)
	}
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	return data
}

// snapshotVersion returns the version of the snapshot build from dist/metadata.json.
func snapshotVersion(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(distDir(), "metadata.json"))
	if err != nil {
		t.Fatalf("read metadata.json: %v", err)
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &meta); err != nil || meta.Version == "" {
		t.Fatalf("metadata.json has no version (err %v)", err)
	}
	return meta.Version
}

type manifestDoc struct {
	Version      string   `json:"version"`
	License      string   `json:"license"`
	PostInstall  []string `json:"post_install"`
	Architecture map[string]struct {
		URL  string   `json:"url"`
		Bin  []string `json:"bin"`
		Hash string   `json:"hash"`
	} `json:"architecture"`
}

func TestRenderedManifest(t *testing.T) {
	data := readManifest(t)
	var m manifestDoc
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("manifest is not JSON: %v", err)
	}

	if want := snapshotVersion(t); m.Version != want {
		t.Errorf("version = %q, want %q (dist/metadata.json)", m.Version, want)
	}
	if m.License != "MIT" {
		t.Errorf("license = %q, want MIT", m.License)
	}

	if len(m.Architecture) != 2 {
		t.Errorf("architecture has %d entries, want exactly 64bit and arm64", len(m.Architecture))
	}
	hex64 := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for _, tt := range []struct{ arch, suffix string }{
		{"64bit", "_windows_amd64.zip"},
		{"arm64", "_windows_arm64.zip"},
	} {
		a, ok := m.Architecture[tt.arch]
		if !ok {
			t.Errorf("architecture lacks %s", tt.arch)
			continue
		}
		if !strings.HasSuffix(a.URL, tt.suffix) {
			t.Errorf("%s url does not end in %s: %q", tt.arch, tt.suffix, a.URL)
		}
		if !strings.Contains(a.URL, "/releases/download/v") {
			t.Errorf("%s url lacks /releases/download/v: %q", tt.arch, a.URL)
		}
		if !hex64.MatchString(a.Hash) {
			t.Errorf("%s hash is not 64 lowercase hex: %q", tt.arch, a.Hash)
		}
		zip, err := os.ReadFile(filepath.Join(distDir(), path.Base(a.URL)))
		if err != nil {
			t.Errorf("%s: read the dist zip: %v", tt.arch, err)
		} else if sum := sha256.Sum256(zip); hex.EncodeToString(sum[:]) != a.Hash {
			t.Errorf("%s hash = %s, want sha256 of %s = %s", tt.arch, a.Hash, path.Base(a.URL), hex.EncodeToString(sum[:]))
		}
		bin := slices.Sorted(slices.Values(a.Bin))
		if !slices.Equal(bin, []string{"agi-hook-shim.exe", "agi.exe"}) {
			t.Errorf("%s bin = %v, want agi-hook-shim.exe and agi.exe", tt.arch, a.Bin)
		}
	}

	script := strings.Join(m.PostInstall, "\n")
	for _, want := range []string{
		"agi-hook-shim.exe",
		"agi.target",
		"XDG_DATA_HOME",
		"USERPROFILE",
		"$dir",
		`.local\share`,
		`agent-config\bin`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("post_install lacks %q", want)
		}
	}
}

// ps runs one command in Windows PowerShell 5.1, the shell every Windows has and
// Scoop's baseline, and returns its combined output. PSModulePath is dropped from
// its environment: a test started from pwsh 7 (as the CI step is) inherits pwsh's
// module path, which hides Windows PowerShell's own Get-FileHash, and Scoop's
// hash check then fails.
func ps(command string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", command)
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !strings.EqualFold(name, "PSModulePath") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	return buf.String(), err
}

// run runs exe with args and returns its combined output and exit code (-1
// when it could not start).
func run(exe string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, args...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return buf.String(), 0
	case errors.As(err, &ee):
		return buf.String(), ee.ExitCode()
	default:
		return buf.String() + err.Error(), -1
	}
}

func TestScoopInstallsSnapshotManifest(t *testing.T) {
	if !*runInstall {
		t.Skip("pass -scoop-install to install the rendered manifest with Scoop (Windows only)")
	}
	if runtime.GOOS != "windows" {
		t.Skip("scoop install runs on Windows only")
	}
	manifest := readManifest(t)
	version := snapshotVersion(t)
	srv := releaseserver.StartT(t, releaseserver.Options{Dir: distDir()})

	rewritten, err := pointManifestAtServer(manifest, srv.URL, srv.Release.Tag)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "agent-config.json")
	if err := os.WriteFile(file, rewritten, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	// post_install puts the launcher under XDG_DATA_HOME when it is set; a
	// fresh directory keeps the test off the real data directory.
	dataHome := t.TempDir()
	t.Setenv("XDG_DATA_HOME", dataHome)

	t.Cleanup(func() { _, _ = ps("scoop uninstall agent-config") })
	if out, err := ps("scoop install '" + file + "'"); err != nil {
		t.Fatalf("scoop install: %v\n%s", err, out)
	}

	prefixOut, err := ps("scoop prefix agent-config")
	if err != nil {
		t.Fatalf("scoop prefix: %v\n%s", err, prefixOut)
	}
	prefix := lastLine(prefixOut)
	if _, err := os.Stat(filepath.Join(prefix, "agi.exe")); err != nil {
		t.Fatalf("scoop prefix %q has no agi.exe: %v", prefix, err)
	}

	// (a) agi through the Scoop shims.
	agi := filepath.Join(scoopRoot(t, prefix), "shims", "agi.exe")
	if out, code := run(agi, "--version"); code != 0 || !strings.Contains(out, version) {
		t.Errorf("%s --version = %q (exit %d), want it to contain %q", agi, strings.TrimSpace(out), code, version)
	}

	// (b) the launcher is a copy of the shim from the app directory.
	binDir := filepath.Join(dataHome, "agent-config", "bin")
	launcher := filepath.Join(binDir, "agi.exe")
	got, err := os.ReadFile(launcher)
	if err != nil {
		t.Fatalf("read launcher: %v", err)
	}
	shim, err := os.ReadFile(filepath.Join(prefix, "agi-hook-shim.exe"))
	if err != nil {
		t.Fatalf("read installed shim: %v", err)
	}
	if !bytes.Equal(got, shim) {
		t.Errorf("%s differs from the installed agi-hook-shim.exe", launcher)
	}

	// (c) agi.target names the agi.exe under the app's current directory.
	targetFile := filepath.Join(binDir, hookcmd.ShimTargetName)
	raw, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("read agi.target: %v", err)
	}
	if bytes.HasPrefix(raw, []byte("\xef\xbb\xbf")) {
		t.Errorf("agi.target starts with a BOM: %q", raw)
	}
	if !bytes.HasSuffix(raw, []byte("\n")) || bytes.HasSuffix(raw, []byte("\n\n")) || bytes.Count(raw, []byte("\n")) != 1 {
		t.Errorf("agi.target must end with exactly one newline and have one line: %q", raw)
	}
	target, err := hookcmd.ParseShimTarget(raw)
	if err != nil {
		t.Fatalf("parse agi.target %q: %v", raw, err)
	}
	if norm := strings.ToLower(strings.ReplaceAll(target, "/", `\`)); !strings.HasSuffix(norm, `\apps\agent-config\current\agi.exe`) {
		t.Errorf(`agi.target = %q, want it to end in \apps\agent-config\current\agi.exe`, target)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("agi.target names a missing file: %v", err)
	}

	// (d) the launcher forwards to the target.
	if out, code := run(launcher, "--version"); code != 0 || !strings.Contains(out, version) {
		t.Errorf("launcher --version = %q (exit %d), want it to contain %q", strings.TrimSpace(out), code, version)
	}

	// (e) without agi.target the launcher exits 2, the code Claude Code treats as a block.
	if err := os.Remove(targetFile); err != nil {
		t.Fatal(err)
	}
	if out, code := run(launcher, "hook", "pre-tool-use"); code != 2 {
		t.Errorf("launcher without agi.target exited %d (output %q), want 2", code, strings.TrimSpace(out))
	}
}

// lastLine returns the last non-empty line of out, trimmed.
func lastLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// scoopRoot returns the Scoop root directory: the part of an app directory
// before \apps\.
func scoopRoot(t *testing.T, appDir string) string {
	t.Helper()
	i := strings.LastIndex(strings.ToLower(appDir), `\apps\`)
	if i < 0 {
		t.Fatalf("scoop prefix %q is not under an apps directory", appDir)
	}
	return appDir[:i]
}
