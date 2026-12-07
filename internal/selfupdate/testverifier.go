package selfupdate

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
)

// FakeBundle is the stand-in Sigstore bundle WithTestVerifier accepts for
// identity and checksums. For tests only.
func FakeBundle(identity string, checksums []byte) []byte {
	sum := sha256.Sum256(checksums)
	return []byte("fake-bundle " + identity + " " + hex.EncodeToString(sum[:]))
}

// WithTestVerifier returns o with Sigstore replaced by a check of FakeBundle.
// It is for tests only and agi itself never uses it.
func WithTestVerifier(o Options) Options {
	o.verifyChecksums = fakeVerify
	return o
}

// fakeVerify stands in for Sigstore: it accepts only the fake bundle made for
// this identity and these checksums.
func fakeVerify(checksums, bundle []byte, identity string) (fileVerifier, error) {
	if !bytes.Equal(bundle, FakeBundle(identity, checksums)) {
		return nil, fmt.Errorf("fake bundle does not match checksums for %s", identity)
	}
	sums := map[string]string{}
	for _, line := range strings.Split(string(checksums), "\n") {
		if sum, name, ok := strings.Cut(line, "  "); ok {
			sums[name] = sum
		}
	}
	return fakeFiles(sums), nil
}

type fakeFiles map[string]string

func (f fakeFiles) VerifyFile(asset, path string) error {
	want, ok := f[asset]
	if !ok {
		return fmt.Errorf("no checksum for %s", asset)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("checksum mismatch for %s", asset)
	}
	return nil
}
