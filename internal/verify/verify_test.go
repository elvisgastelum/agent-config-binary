package verify

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	protobundle "github.com/sigstore/protobuf-specs/gen/pb-go/bundle/v1"
	protocommon "github.com/sigstore/protobuf-specs/gen/pb-go/common/v1"
	protodsse "github.com/sigstore/protobuf-specs/gen/pb-go/dsse"
	protorekor "github.com/sigstore/protobuf-specs/gen/pb-go/rekor/v1"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/testing/ca"
	"google.golang.org/protobuf/encoding/protojson"
)

const (
	linuxAsset  = "agent-config_1.0.0_linux_amd64.tar.gz"
	darwinAsset = "agent-config_1.0.0_darwin_arm64.tar.gz"
)

var (
	linuxBytes  = []byte("linux archive bytes")
	darwinBytes = []byte("darwin archive bytes")
)

func sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func goodChecksums() []byte {
	return []byte(sum(darwinBytes) + "  " + darwinAsset + "\n" + sum(linuxBytes) + "  " + linuxAsset + "\n")
}

func writeFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func flipByte(b []byte) []byte {
	out := append([]byte(nil), b...)
	out[len(out)/2] ^= 0x01
	return out
}

func opts(vs *ca.VirtualSigstore) Options {
	return Options{TrustedMaterial: vs, skipSCT: true}
}

// verified returns VerifiedChecksums for data signed by IdentityBinary.
func verified(t *testing.T, data []byte) VerifiedChecksums {
	t.Helper()
	vs := newSigstore(t)
	c, err := VerifyChecksums(data, signBundle(t, vs, IdentityBinary, Issuer, data), opts(vs))
	if err != nil {
		t.Fatalf("VerifyChecksums: %v", err)
	}
	return c
}

func TestParseChecksums(t *testing.T) {
	h := sum(linuxBytes)
	ok := map[string]string{
		"two spaces":       h + "  a.tar.gz\n",
		"star separator":   h + " *a.tar.gz\n",
		"no final newline": h + "  a.tar.gz",
		"two lines":        h + "  a.tar.gz\n" + h + "  b.tar.gz\n",
	}
	for name, in := range ok {
		t.Run("ok/"+name, func(t *testing.T) {
			if _, err := parseChecksums([]byte(in)); err != nil {
				t.Fatalf("parseChecksums: %v", err)
			}
		})
	}

	malformed := map[string]string{
		"too short":        h + "  \n",
		"uppercase hex":    strings.ToUpper(h) + "  a\n",
		"non-hex":          strings.Repeat("z", 64) + "  a\n",
		"one space":        h + " a.tar.gz\n",
		"empty":            "",
		"blank in middle":  h + "  a\n\n" + h + "  b\n",
		"crlf":             h + "  a\r\n",
		"slash in name":    h + "  dir/a\n",
		"leading space":    h + "   a\n",
		"only newline":     "\n",
		"backslash":        h + "  a\\b\n",
		"trailing blank":   h + "  a\n\n",
		"short hash":       h[:60] + "  a\n",
		"trailing space":   h + "  a \n",
		"no name":          h + "  \n",
		"tab separator":    h + "\ta.tar.gz\n",
		"star and leading": h + " * a\n",
	}
	for name, in := range malformed {
		t.Run("malformed/"+name, func(t *testing.T) {
			m, err := parseChecksums([]byte(in))
			if !errors.Is(err, ErrMalformedChecksums) {
				t.Fatalf("err = %v, want ErrMalformedChecksums", err)
			}
			if m != nil {
				t.Fatalf("entries not nil on error")
			}
		})
	}

	other := sum(darwinBytes)
	for name, in := range map[string]string{
		"same digest":      h + "  a\n" + h + "  a\n",
		"different digest": h + "  a\n" + other + "  a\n",
	} {
		t.Run("duplicate/"+name, func(t *testing.T) {
			if _, err := parseChecksums([]byte(in)); !errors.Is(err, ErrDuplicateEntry) {
				t.Fatalf("err = %v, want ErrDuplicateEntry", err)
			}
		})
	}
}

func TestVerifyFile(t *testing.T) {
	c := verified(t, goodChecksums())
	linux := writeFile(t, linuxAsset, linuxBytes)
	darwin := writeFile(t, darwinAsset, darwinBytes)

	t.Run("match", func(t *testing.T) {
		if err := c.VerifyFile(linuxAsset, linux); err != nil {
			t.Fatal(err)
		}
		if err := c.VerifyFile(darwinAsset, darwin); err != nil {
			t.Fatal(err)
		}
		if err := c.Verify(linuxAsset, strings.NewReader(string(linuxBytes))); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("one byte changed", func(t *testing.T) {
		p := writeFile(t, linuxAsset, flipByte(linuxBytes))
		if err := c.VerifyFile(linuxAsset, p); !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
	})
	t.Run("asset not listed", func(t *testing.T) {
		p := writeFile(t, "x", linuxBytes)
		if err := c.VerifyFile("agent-config_1.0.0_windows_amd64.zip", p); !errors.Is(err, ErrMissingEntry) {
			t.Fatalf("err = %v, want ErrMissingEntry", err)
		}
	})
	t.Run("content under another name", func(t *testing.T) {
		if err := c.VerifyFile(darwinAsset, linux); !errors.Is(err, ErrChecksumMismatch) {
			t.Fatalf("err = %v, want ErrChecksumMismatch", err)
		}
	})
	t.Run("near-miss names", func(t *testing.T) {
		for _, name := range []string{"./" + linuxAsset, linuxAsset + " ", strings.ToUpper(linuxAsset), " " + linuxAsset, ""} {
			if err := c.VerifyFile(name, linux); !errors.Is(err, ErrMissingEntry) {
				t.Errorf("%q: err = %v, want ErrMissingEntry", name, err)
			}
			if err := c.Verify(name, strings.NewReader(string(linuxBytes))); !errors.Is(err, ErrMissingEntry) {
				t.Errorf("Verify %q: err = %v, want ErrMissingEntry", name, err)
			}
		}
	})
	t.Run("missing file", func(t *testing.T) {
		if err := c.VerifyFile(linuxAsset, filepath.Join(t.TempDir(), "nope")); !errors.Is(err, ErrRead) {
			t.Fatalf("err = %v, want ErrRead", err)
		}
	})
	t.Run("directory", func(t *testing.T) {
		if err := c.VerifyFile(linuxAsset, t.TempDir()); !errors.Is(err, ErrRead) {
			t.Fatalf("err = %v, want ErrRead", err)
		}
	})
	t.Run("zero value", func(t *testing.T) {
		var z VerifiedChecksums
		if err := z.VerifyFile(linuxAsset, linux); !errors.Is(err, ErrMissingEntry) {
			t.Fatalf("err = %v, want ErrMissingEntry", err)
		}
		if err := z.Verify(linuxAsset, strings.NewReader("")); !errors.Is(err, ErrMissingEntry) {
			t.Fatalf("err = %v, want ErrMissingEntry", err)
		}
		if z.Identity() != "" {
			t.Fatalf("identity = %q", z.Identity())
		}
	})
}

// signBundleAt is signBundle with an explicit signing time.
func signBundleAt(t *testing.T, vs *ca.VirtualSigstore, identity, issuer string, artifact []byte, at time.Time) []byte {
	t.Helper()
	e, err := vs.SignAtTime(identity, issuer, artifact, at)
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	vc, err := e.VerificationContent()
	if err != nil {
		t.Fatalf("verification content: %v", err)
	}
	sc, err := e.SignatureContent()
	if err != nil {
		t.Fatalf("signature content: %v", err)
	}
	ms, ok := sc.(*bundle.MessageSignature)
	if !ok {
		t.Fatalf("signature content is %T, want a message signature", sc)
	}
	entries, err := e.TlogEntries()
	if err != nil || len(entries) != 1 {
		t.Fatalf("tlog entries: %v (%d)", err, len(entries))
	}
	tle := logEntry(t, vs, entries[0])
	timestamps, err := e.Timestamps()
	if err != nil {
		t.Fatalf("timestamps: %v", err)
	}
	var rfc3161 []*protocommon.RFC3161SignedTimestamp
	for _, ts := range timestamps {
		rfc3161 = append(rfc3161, &protocommon.RFC3161SignedTimestamp{SignedTimestamp: ts})
	}
	pb := &protobundle.Bundle{
		MediaType: "application/vnd.dev.sigstore.bundle.v0.3+json",
		VerificationMaterial: &protobundle.VerificationMaterial{
			Content: &protobundle.VerificationMaterial_Certificate{
				Certificate: &protocommon.X509Certificate{RawBytes: vc.Certificate().Raw},
			},
			TlogEntries:               []*protorekor.TransparencyLogEntry{tle},
			TimestampVerificationData: &protobundle.TimestampVerificationData{Rfc3161Timestamps: rfc3161},
		},
		Content: &protobundle.Bundle_MessageSignature{
			MessageSignature: &protocommon.MessageSignature{
				MessageDigest: &protocommon.HashOutput{Algorithm: protocommon.HashAlgorithm_SHA2_256, Digest: ms.Digest()},
				Signature:     ms.Signature(),
			},
		},
	}
	b, err := bundle.NewBundle(pb)
	if err != nil {
		t.Fatalf("new bundle: %v", err)
	}
	out, err := b.MarshalJSON()
	if err != nil {
		t.Fatalf("marshal bundle: %v", err)
	}
	return out
}

// tamperSignature flips a byte of messageSignature.signature in bundle JSON.
func tamperSignature(t *testing.T, bundleJSON []byte) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(bundleJSON, &m); err != nil {
		t.Fatal(err)
	}
	ms, ok := m["messageSignature"].(map[string]any)
	if !ok {
		t.Fatalf("no messageSignature in bundle: %v", m)
	}
	raw, err := base64.StdEncoding.DecodeString(ms["signature"].(string))
	if err != nil {
		t.Fatal(err)
	}
	ms["signature"] = base64.StdEncoding.EncodeToString(flipByte(raw))
	out, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestVerifyChecksums(t *testing.T) {
	vs := newSigstore(t)
	checksums := goodChecksums()
	const evil = "https://github.com/evil/agent-config-binary/.github/workflows/release.yml@refs/heads/main"

	t.Run("accepted identities", func(t *testing.T) {
		for _, id := range Identities() {
			c, err := VerifyChecksums(checksums, signBundle(t, vs, id, Issuer, checksums), opts(vs))
			if err != nil {
				t.Fatalf("%s: %v", id, err)
			}
			if c.Identity() != id {
				t.Fatalf("identity = %q, want %q", c.Identity(), id)
			}
		}
	})

	otherVS := newSigstore(t)
	tampered := flipByte(checksums)
	good := signBundle(t, vs, IdentityBinary, Issuer, checksums)
	skewed := signBundleAt(t, vs, IdentityBinary, Issuer, checksums, time.Now().Add(-2*time.Hour))

	cases := []struct {
		name      string
		checksums []byte
		bundle    []byte
		opts      Options
		want      error
	}{
		{"wrong repo identity", checksums, signBundle(t, vs, evil, Issuer, checksums), opts(vs), ErrSignature},
		{"wrong ref identity", checksums, signBundle(t, vs, strings.Replace(IdentityBinary, "main", "dev", 1), Issuer, checksums), opts(vs), ErrSignature},
		{"wrong issuer", checksums, signBundle(t, vs, IdentityBinary, "https://accounts.google.com", checksums), opts(vs), ErrSignature},
		{"tampered checksums", tampered, good, opts(vs), ErrSignature},
		{"untrusted CA", checksums, signBundle(t, otherVS, IdentityBinary, Issuer, checksums), opts(vs), ErrSignature},
		{"time outside cert validity", checksums, skewed, opts(vs), ErrSignature},
		{"nil bundle", checksums, nil, opts(vs), ErrMissingBundle},
		{"empty bundle", checksums, []byte{}, opts(vs), ErrMissingBundle},
		{"whitespace bundle", checksums, []byte(" \n\t "), opts(vs), ErrMissingBundle},
		{"garbage bundle", checksums, []byte("not json"), opts(vs), ErrInvalidBundle},
		{"empty object bundle", checksums, []byte("{}"), opts(vs), ErrInvalidBundle},
		{"tampered signature", checksums, tamperSignature(t, good), opts(vs), ErrSignature},
		{"nil trusted root", checksums, good, Options{skipSCT: true}, ErrNoTrustedRoot},
		{"stable only, binary signed", checksums, good, Options{TrustedMaterial: vs, Identities: []string{IdentityStable}, skipSCT: true}, ErrSignature},
		{"empty identities", checksums, good, Options{TrustedMaterial: vs, Identities: []string{}, skipSCT: true}, ErrIdentityNotAllowed},
		{"unknown identity", checksums, good, Options{TrustedMaterial: vs, Identities: []string{IdentityBinary, evil}, skipSCT: true}, ErrIdentityNotAllowed},
		{"SCT required", checksums, good, Options{TrustedMaterial: vs}, ErrSignature},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := VerifyChecksums(tc.checksums, tc.bundle, tc.opts)
			if err == nil {
				t.Fatal("want an error")
			}
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if c.Identity() != "" {
				t.Fatalf("identity = %q on error", c.Identity())
			}
			if verr := c.VerifyFile(linuxAsset, writeFile(t, "a", linuxBytes)); !errors.Is(verr, ErrMissingEntry) {
				t.Fatalf("zero value accepted a file: %v", verr)
			}
		})
	}

	t.Run("binary only passes", func(t *testing.T) {
		c, err := VerifyChecksums(checksums, good, Options{TrustedMaterial: vs, Identities: []string{IdentityBinary}, skipSCT: true})
		if err != nil || c.Identity() != IdentityBinary {
			t.Fatalf("got %q, %v", c.Identity(), err)
		}
	})
	t.Run("both listed passes", func(t *testing.T) {
		if _, err := VerifyChecksums(checksums, good, Options{TrustedMaterial: vs, Identities: Identities(), skipSCT: true}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestVerifyChecksumsSignedButBadContent(t *testing.T) {
	vs := newSigstore(t)
	h := sum(linuxBytes)
	for _, tc := range []struct {
		name string
		data string
		want error
	}{
		{"malformed", h + " one-space\n", ErrMalformedChecksums},
		{"uppercase", strings.ToUpper(h) + "  a\n", ErrMalformedChecksums},
		{"empty", "", ErrMalformedChecksums},
		{"duplicate", h + "  a\n" + h + "  a\n", ErrDuplicateEntry},
		{"duplicate different digest", h + "  a\n" + sum(darwinBytes) + "  a\n", ErrDuplicateEntry},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.data)
			c, err := VerifyChecksums(data, signBundle(t, vs, IdentityBinary, Issuer, data), opts(vs))
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if c.Identity() != "" {
				t.Fatalf("identity = %q on error", c.Identity())
			}
		})
	}
}

func TestVerifyRelease(t *testing.T) {
	vs := newSigstore(t)
	checksums := goodChecksums()
	b := signBundle(t, vs, IdentityBinary, Issuer, checksums)
	linux := writeFile(t, linuxAsset, linuxBytes)

	if err := VerifyRelease(linux, linuxAsset, checksums, b, opts(vs)); err != nil {
		t.Fatalf("VerifyRelease: %v", err)
	}
	bad := writeFile(t, linuxAsset, flipByte(linuxBytes))
	if err := VerifyRelease(bad, linuxAsset, checksums, b, opts(vs)); !errors.Is(err, ErrChecksumMismatch) {
		t.Fatalf("archive mismatch: %v", err)
	}
	if err := VerifyRelease(linux, linuxAsset, flipByte(checksums), b, opts(vs)); !errors.Is(err, ErrSignature) {
		t.Fatalf("tampered checksums: %v", err)
	}
	if err := VerifyRelease(linux, "other.tar.gz", checksums, b, opts(vs)); !errors.Is(err, ErrMissingEntry) {
		t.Fatalf("unlisted asset: %v", err)
	}
	if err := VerifyRelease(filepath.Join(t.TempDir(), "nope"), linuxAsset, checksums, b, opts(vs)); !errors.Is(err, ErrRead) {
		t.Fatalf("missing archive: %v", err)
	}
}

func TestVerifyChecksumsRefusesUnsupportedBundleShapes(t *testing.T) {
	vs := newSigstore(t)
	checksums := goodChecksums()
	good := signBundle(t, vs, IdentityBinary, Issuer, checksums)

	mutate := func(t *testing.T, f func(*protobundle.Bundle)) []byte {
		t.Helper()
		var pb protobundle.Bundle
		if err := protojson.Unmarshal(good, &pb); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		f(&pb)
		out, err := protojson.Marshal(&pb)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return out
	}

	cases := map[string][]byte{
		"dsse envelope": mutate(t, func(pb *protobundle.Bundle) {
			pb.Content = &protobundle.Bundle_DsseEnvelope{DsseEnvelope: &protodsse.Envelope{
				Payload:     []byte("payload"),
				PayloadType: "application/vnd.in-toto+json",
				Signatures:  []*protodsse.Signature{{Sig: []byte("sig"), Keyid: "k"}},
			}}
		}),
		"public key hint": mutate(t, func(pb *protobundle.Bundle) {
			pb.VerificationMaterial.Content = &protobundle.VerificationMaterial_PublicKey{
				PublicKey: &protocommon.PublicKeyIdentifier{Hint: "x"},
			}
		}),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			var b bundle.Bundle
			if err := b.UnmarshalJSON(raw); err != nil {
				t.Fatalf("crafted bundle must still parse: %v", err)
			}
			c, err := VerifyChecksums(checksums, raw, opts(vs))
			if !errors.Is(err, ErrInvalidBundle) {
				t.Fatalf("err = %v, want ErrInvalidBundle", err)
			}
			if c.Identity() != "" {
				t.Fatalf("identity = %q on error", c.Identity())
			}
			if verr := c.VerifyFile(linuxAsset, writeFile(t, "a", linuxBytes)); !errors.Is(verr, ErrMissingEntry) {
				t.Fatalf("zero value accepted a file: %v", verr)
			}
		})
	}
}
