// Package selfupdatetest builds fake releases and installs so tests in other
// packages can drive selfupdate against tools/releaseserver. Tests only.
package selfupdatetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/selfupdate"
	"github.com/elvisgastelum/agent-config/internal/verify"
	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

// OldBinary is the content of an installed executable before an update.
const OldBinary = "old-binary\n"

func skipWindows(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("executes a shell-script binary")
	}
}

func assetName(version string) string {
	return "agent-config_" + version + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
}

// WriteRelease writes a GoReleaser-like dist dir for version, signed (fake) as
// the stable repo, or as the pre repo when pre is set. An empty script means a
// shell script printing version. It returns the dir.
func WriteRelease(t testing.TB, version, script string, pre bool) string {
	t.Helper()
	skipWindows(t)
	dir := t.TempDir()
	if script == "" {
		script = "#!/bin/sh\necho " + version + "\n"
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte(script)
	if err := tw.WriteHeader(&tar.Header{Name: "agi", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	name := assetName(version)
	checksums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n")
	identity := verify.IdentityStable
	if pre {
		identity = verify.IdentityBinary
	}
	files := map[string][]byte{
		name:                  archive,
		verify.ChecksumsAsset: checksums,
		verify.BundleAsset:    selfupdate.FakeBundle(identity, checksums),
	}
	for n, data := range files {
		if err := os.WriteFile(filepath.Join(dir, n), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Serve serves the stable and pre release dirs behind one URL; "" means that
// repo has no release. It returns the base URL.
func Serve(t testing.TB, stableDir, preDir string) string {
	t.Helper()
	var stableH, preH http.Handler
	if stableDir != "" {
		stableH = releaseserver.StartT(t, releaseserver.Options{Dir: stableDir, Repos: []string{selfupdate.StableRepo}, Stable: true}).Handler()
	}
	if preDir != "" {
		preH = releaseserver.StartT(t, releaseserver.Options{Dir: preDir, Repos: []string{selfupdate.PreRepo}}).Handler()
	}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, repo := stableH, selfupdate.StableRepo
		if strings.Contains(r.URL.Path, "/elvisgastelum/agent-config-binary/") {
			h, repo = preH, selfupdate.PreRepo
		}
		switch {
		case h != nil:
			h.ServeHTTP(w, r)
		case r.URL.Path == "/repos/"+repo+"/releases":
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(front.Close)
	return front.URL
}

// Install is an install.sh-style install in a temp dir.
type Install struct{ Dir, Exe, Receipt string }

// NewInstall writes an old executable and a receipt for version on channel.
func NewInstall(t testing.TB, version, channel string) Install {
	t.Helper()
	dir := t.TempDir()
	in := Install{Dir: dir, Exe: filepath.Join(dir, "agi"), Receipt: filepath.Join(dir, selfupdate.ReceiptName)}
	rec := selfupdate.Receipt{
		Schema: 1, Method: "install.sh", Channel: channel, Version: version, Repo: selfupdate.StableRepo,
		Asset: assetName(version), SHA256: strings.Repeat("ab", 32),
		Signature: "cosign", InstalledAt: "2026-01-01T00:00:00Z",
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Exe, []byte(OldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Receipt, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	return in
}

// Options are selfupdate options for this install against baseURL, with the
// test verifier.
func (i Install) Options(baseURL, current string) selfupdate.Options {
	env := paths.New(map[string]string{"HOME": filepath.Join(i.Dir, "home")}, paths.Posix(), nil)
	return selfupdate.WithTestVerifier(selfupdate.Options{Executable: i.Exe, Current: current, BaseURL: baseURL, Env: &env})
}
