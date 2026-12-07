package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

func TestShimIsEmbedded(t *testing.T) {
	for _, name := range []string{"run.mjs", "hooks.mjs", "vitest.mjs"} {
		data, err := hookrecFS.ReadFile("hookrec/" + name)
		if err != nil || len(data) == 0 {
			t.Errorf("hookrec/%s not embedded: %v", name, err)
		}
	}
}

func TestNamedMatchesWholePathComponents(t *testing.T) {
	sb := hookfixtures.Placeholder
	cases := []struct {
		rel      string
		mentions []string
		want     bool
	}{
		{"tmp/a-000001", []string{`{"cwd":"` + sb + `/tmp/a-000001"}`}, true},
		{"tmp/a-000001", []string{"cat " + sb + "/tmp/a-000001 | x"}, true},
		{"tmp/a-00000", []string{sb + "/tmp/a-000001"}, false},
		// A deeper path names the parents only through pruneTree's keep rule.
		{"tmp", []string{sb + "/tmp/a-000001/f"}, false},
		{"tmp/a b", []string{`"` + sb + `/tmp/a b"`}, true},
		{"tmp/x", []string{"no sandbox here"}, false},
	}
	for _, c := range cases {
		if got := named(c.rel, c.mentions); got != c.want {
			t.Errorf("named(%q, %q) = %v, want %v", c.rel, c.mentions, got, c.want)
		}
	}
}

func TestPruneTreeKeepsNamedPathsParentsAndChildren(t *testing.T) {
	var entries []rawEntry
	for _, p := range []string{"home", "project", "tmp", "tmp/a-000001", "tmp/a-000001/f", "tmp/b-000002", "tmp/b-000002/g"} {
		entries = append(entries, rawEntry{Path: p, Dir: true})
	}
	got := pruneTree(entries, []string{hookfixtures.Placeholder + "/tmp/a-000001"})
	var paths []string
	for _, e := range got {
		paths = append(paths, e.Path)
	}
	want := []string{"tmp", "tmp/a-000001", "tmp/a-000001/f"}
	if !slices.Equal(paths, want) {
		t.Errorf("pruneTree kept %v, want %v", paths, want)
	}
}

func TestMentionsSkipTMPDIRAndUnescapeSpaces(t *testing.T) {
	c := hookfixtures.Case{
		Args: []byte(`["pbcopy < {sandbox}/tmp/a\\ b/f"]`),
		Env:  map[string]string{"TMPDIR": "{sandbox}/tmp", "HOME": "{sandbox}/home"},
	}
	got := strings.Join(mentions(c), "\n")
	if strings.Contains(got, "{sandbox}/tmp\n") || strings.HasSuffix(got, "{sandbox}/tmp") {
		t.Errorf("mentions include TMPDIR: %q", got)
	}
	if !strings.Contains(got, "{sandbox}/tmp/a b/f") || !strings.Contains(got, "{sandbox}/home") {
		t.Errorf("mentions = %q, want the unescaped path and HOME", got)
	}
}

func TestHooksReadmePinsTheSource(t *testing.T) {
	got := hooksReadme("v0.26.0", "abc123", "v26.0.0")
	for _, want := range []string{"go run ./tools/golden hooks", "v0.26.0", "abc123", "v26.0.0", "internal/hookfixtures"} {
		if !strings.Contains(got, want) {
			t.Errorf("README does not mention %q", want)
		}
	}
}
