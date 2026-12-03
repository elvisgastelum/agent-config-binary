package main

import "testing"

func TestValidateRef(t *testing.T) {
	if err := ValidateRef("v0.26.0"); err != nil {
		t.Errorf("v0.26.0 refused: %v", err)
	}
	for _, ref := range []string{"main", "0123456789abcdef0123456789abcdef01234567", "0.26.0", "v0.26", "v0.26.0-rc1", ""} {
		if err := ValidateRef(ref); err == nil {
			t.Errorf("%q accepted", ref)
		}
	}
}

func TestPeeledCommit(t *testing.T) {
	annotated := "aaa\trefs/tags/v0.26.0\nbbb\trefs/tags/v0.26.0^{}\n"
	if got, err := peeledCommit(annotated, "v0.26.0"); err != nil || got != "bbb" {
		t.Errorf("annotated: %q %v", got, err)
	}
	if got, err := peeledCommit("ccc\trefs/tags/v0.26.0\n", "v0.26.0"); err != nil || got != "ccc" {
		t.Errorf("lightweight: %q %v", got, err)
	}
	if _, err := peeledCommit("", "v0.26.0"); err == nil {
		t.Error("missing tag accepted")
	}
}
