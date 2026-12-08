package selfupdate

import "testing"

// TestChecksumVerifierGuard proves the hook can replace the Sigstore check
// only inside a go test binary: outside one the setter is inert.
func TestChecksumVerifierGuard(t *testing.T) {
	if got := withChecksumVerifier(Options{}, fakeVerify, false); got.verifyChecksums != nil {
		t.Fatal("verifier set outside go test")
	}
	if got := withChecksumVerifier(Options{}, fakeVerify, true); got.verifyChecksums == nil {
		t.Fatal("verifier not set under go test")
	}
	if !testing.Testing() {
		t.Fatal("testing.Testing() is false under go test")
	}
	if got := WithChecksumVerifier(Options{}, fakeVerify); got.verifyChecksums == nil {
		t.Fatal("WithChecksumVerifier did not apply under go test")
	}
}
