package main

import (
	"slices"
	"testing"
)

func TestNewerPatch(t *testing.T) {
	tags := []string{"v0.25.9", "v0.26.0", "v0.26.2", "v0.26.10", "v0.27.0", "v1.26.5", "v0.26.1", "nightly"}
	if got, ok := NewerPatch("v0.26.0", tags); !ok || got != "v0.26.10" {
		t.Errorf("got %q %v", got, ok)
	}
	if _, ok := NewerPatch("v0.26.10", tags); ok {
		t.Error("v0.26.10 should be newest")
	}
	if _, ok := NewerPatch("v0.28.0", tags); ok {
		t.Error("no tags for 0.28")
	}
	if _, ok := NewerPatch("main", tags); ok {
		t.Error("non-semver ref")
	}
}

func TestHasTag(t *testing.T) {
	tags := []string{"v0.26.0", "v0.26.1"}
	if !HasTag("0.26.1", tags) || HasTag("0.26.2", tags) || HasTag("v0.26.1", tags) {
		t.Error("HasTag mismatch")
	}
}

func TestParseTags(t *testing.T) {
	out := "a\trefs/tags/v0.1.0\nb\trefs/tags/v0.1.0^{}\nc\trefs/tags/v0.2.0\nd\trefs/heads/main\n"
	if got := parseTags(out); !slices.Equal(got, []string{"v0.1.0", "v0.2.0"}) {
		t.Errorf("got %v", got)
	}
}
