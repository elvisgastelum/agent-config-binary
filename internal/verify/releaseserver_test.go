package verify

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

const serverRepo = "elvisgastelum/agent-config-binary"

type dist struct {
	dir       string
	version   string
	assets    []string // archive names
	checksums []byte
	bundle    []byte
}

// newDist writes a dist dir the way GoReleaser leaves it: two archives, a
// sorted checksums.txt and a signed bundle.
func newDist(t *testing.T) (dist, Options) {
	t.Helper()
	d := dist{dir: t.TempDir(), version: "0.30.0-alpha.1"}
	for _, platform := range []string{"darwin_arm64", "linux_amd64"} {
		name := fmt.Sprintf("agent-config_%s_%s.tar.gz", d.version, platform)
		data := make([]byte, 2048)
		if _, err := rand.Read(data); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d.dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
		d.assets = append(d.assets, name)
		d.checksums = append(d.checksums, []byte(sum(data)+"  "+name+"\n")...)
	}
	sort.Strings(d.assets)
	vs := newSigstore(t)
	d.bundle = signBundle(t, vs, IdentityBinary, Issuer, d.checksums)
	d.write(t, ChecksumsAsset, d.checksums)
	d.write(t, BundleAsset, d.bundle)
	return d, opts(vs)
}

func (d dist) write(t *testing.T, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(d.dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// download serves d.dir and downloads every asset into a fresh dir.
func download(t *testing.T, d dist) string {
	t.Helper()
	s := releaseserver.StartT(t, releaseserver.Options{Dir: d.dir, Repos: []string{serverRepo}})
	out := t.TempDir()
	for _, name := range append([]string{ChecksumsAsset, BundleAsset}, d.assets...) {
		resp, err := http.Get(s.DownloadURL(serverRepo, name))
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", name, resp.StatusCode)
		}
		if err := os.WriteFile(filepath.Join(out, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func verifyDownloaded(t *testing.T, d dist, dir string, o Options) error {
	t.Helper()
	checksums, err := os.ReadFile(filepath.Join(dir, ChecksumsAsset))
	if err != nil {
		t.Fatal(err)
	}
	bundleJSON, err := os.ReadFile(filepath.Join(dir, BundleAsset))
	if err != nil {
		t.Fatal(err)
	}
	c, err := VerifyChecksums(checksums, bundleJSON, o)
	if err != nil {
		return err
	}
	for _, name := range d.assets {
		if err := c.VerifyFile(name, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

func TestFakeReleaseServer(t *testing.T) {
	t.Run("real files pass", func(t *testing.T) {
		d, o := newDist(t)
		dir := download(t, d)
		if err := verifyDownloaded(t, d, dir, o); err != nil {
			t.Fatal(err)
		}
		for _, name := range d.assets {
			if err := VerifyRelease(filepath.Join(dir, name), name, d.checksums, d.bundle, o); err != nil {
				t.Fatalf("VerifyRelease %s: %v", name, err)
			}
		}
	})

	t.Run("tampered archive", func(t *testing.T) {
		d, o := newDist(t)
		p := filepath.Join(d.dir, d.assets[0])
		data, _ := os.ReadFile(p)
		d.write(t, d.assets[0], flipByte(data))
		if err := verifyDownloaded(t, d, download(t, d), o); !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
	})

	t.Run("tampered checksums", func(t *testing.T) {
		d, o := newDist(t)
		d.write(t, ChecksumsAsset, flipByte(d.checksums))
		if err := verifyDownloaded(t, d, download(t, d), o); !errors.Is(err, ErrSignature) {
			t.Fatalf("err = %v, want ErrSignature", err)
		}
	})

	t.Run("tampered bundle", func(t *testing.T) {
		d, o := newDist(t)
		d.write(t, BundleAsset, tamperSignature(t, d.bundle))
		if err := verifyDownloaded(t, d, download(t, d), o); !errors.Is(err, ErrSignature) {
			t.Fatalf("err = %v, want ErrSignature", err)
		}
	})

	t.Run("wrong identity option", func(t *testing.T) {
		d, o := newDist(t)
		o.Identities = []string{IdentityStable}
		if err := verifyDownloaded(t, d, download(t, d), o); !errors.Is(err, ErrSignature) {
			t.Fatalf("err = %v, want ErrSignature", err)
		}
	})
}
