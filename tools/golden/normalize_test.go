package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestNormalizer(t *testing.T) (*Normalizer, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "agi-golden-x")
	ts := filepath.Join(base, "ts")
	for _, d := range []string{filepath.Join(root, "home"), filepath.Join(root, "project"), filepath.Join(root, "bin"), ts} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	node := filepath.Join(base, "nodebin", "node")
	if err := os.MkdirAll(filepath.Dir(node), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(node, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return NewNormalizer(root, ts, node, "0.26.0", "v26.14.0"), root
}

func TestNormalizerPaths(t *testing.T) {
	n, root := newTestNormalizer(t)
	// On Windows the paths are fed with slashes, one of the forms the normalizer knows; the
	// mixed form root + "/home" is not a path the tools produce. ToSlash is the identity elsewhere.
	root = filepath.ToSlash(root)
	cases := map[string]string{
		root + "/home/.claude/x":                       "<HOME>/.claude/x",
		root + "/project/a":                            "<PROJECT>/a",
		root + "/bin:" + root + "/other":               "<BIN>:<TMP>/other",
		strings.TrimPrefix(root, "/") + "/home/backup": "<HOME>/backup",
	}
	for in, want := range cases {
		if got := n.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
	if got := n.Text("run " + filepath.ToSlash(filepath.Join(filepath.Dir(root), "ts", "dist", "cli.mjs"))); got != "run <TS>/dist/cli.mjs" {
		t.Errorf("ts dir: %q", got)
	}
	if got := n.Text(filepath.ToSlash(filepath.Join(filepath.Dir(root), "nodebin", "node"))); got != "<NODE>" {
		t.Errorf("node: %q", got)
	}
}

func TestNormalizerSymlinkForm(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	link := filepath.Join(base, "link")
	if err := os.MkdirAll(filepath.Join(real, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	n := NewNormalizer(link, "", "", "0.26.0", "")
	realResolved, _ := filepath.EvalSymlinks(real)
	if got := n.Text(filepath.ToSlash(filepath.Join(realResolved, "home", "f"))); got != "<HOME>/f" {
		t.Errorf("resolved form: %q", got)
	}
	if got := n.Text(filepath.ToSlash(filepath.Join(link, "home", "f"))); got != "<HOME>/f" {
		t.Errorf("given form: %q", got)
	}
}

func TestNormalizerStampsAndTimestamps(t *testing.T) {
	n, _ := newTestNormalizer(t)
	in := "backup 2026-01-02T03-04-05-678Z at 2026-01-02T03:04:05.123Z and 2026-01-02T03:04:05+02:00 and 2026-01-02T03:04:05Z"
	want := "backup <STAMP> at <TIMESTAMP> and <TIMESTAMP> and <TIMESTAMP>"
	if got := n.Text(in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNormalizerVersionOnlyTargeted(t *testing.T) {
	n, _ := newTestNormalizer(t)
	cases := map[string]string{
		`{"version":   "0.26.0"}`:   `{"version": "<VERSION>"}`,
		`"version": "1.0.0"`:        `"version": "1.0.0"`,
		"installed at 0.26.0.":      "installed at <VERSION>.",
		"installed at v0.26.0":      "installed at <VERSION>",
		"value 0.26.0 stays":        "value 0.26.0 stays",
		"at 0.26.01":                "at 0.26.01",
		"range 10.26.0 and v0.26.0": "range 10.26.0 and v0.26.0",
		"node v26.14.0 here":        "node <NODE_VERSION> here",
		"other node v26.14.1 stays": "other node v26.14.1 stays",
	}
	for in, want := range cases {
		if got := n.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizerSHAMap(t *testing.T) {
	n, root := newTestNormalizer(t)
	root = filepath.ToSlash(root)
	raw := []byte("path " + root + "/home/x\n")
	rawSum := sha256Hex(raw)
	normSum := sha256Hex([]byte("path <HOME>/x\n"))
	if got := n.Text(`{"sha256": "` + rawSum + `"}`); !strings.Contains(got, rawSum) {
		t.Fatalf("replaced before Learn: %q", got)
	}
	n.Learn(raw)
	if got := n.Text(`{"sha256": "` + rawSum + `"}`); got != `{"sha256": "`+normSum+`"}` {
		t.Errorf("after Learn: %q", got)
	}
	n.Learn([]byte("plain"))
	if got := n.Text(sha256Hex([]byte("plain"))); got != sha256Hex([]byte("plain")) {
		t.Errorf("unchanged content mapped: %q", got)
	}
}

func TestRulesTokens(t *testing.T) {
	if len(Rules()) == 0 {
		t.Fatal("no rules")
	}
	for _, r := range Rules() {
		if r.Token == "" || r.Description == "" {
			t.Errorf("incomplete rule %+v", r)
		}
	}
}

func TestNormalizerStamps(t *testing.T) {
	n, _ := newTestNormalizer(t)
	const a, b, c = "2025-01-01T00-00-00-000Z", "2026-02-02T10-00-00-000Z", "2026-02-02T10-00-00-001Z"
	if got := n.Text("x/" + b + "/y " + b); got != "x/<STAMP>/y <STAMP>" {
		t.Errorf("first stamp = %q", got)
	}
	if got := n.Text(a + " " + b + " " + a); got != "<STAMP-2> <STAMP> <STAMP-2>" {
		t.Errorf("same stamp twice = %q", got)
	}
	// Stamps learned in one call (one command) share a token, whatever the order.
	m, _ := newTestNormalizer(t)
	m.LearnStamps(c+" "+b, a)
	if got := m.Text(c + " " + b + " " + a); got != "<STAMP> <STAMP> <STAMP>" {
		t.Errorf("one call = %q", got)
	}
	// A later call gets the next number; already known stamps keep theirs.
	m.LearnStamps(c, "2026-03-03T00-00-00-000Z", "2026-03-03T00-00-00-007Z")
	if got := m.Text(c + " 2026-03-03T00-00-00-007Z"); got != "<STAMP> <STAMP-2>" {
		t.Errorf("separate calls = %q", got)
	}
	// An unregistered stamp starts its own group on first sight.
	if got := m.Text("2027-01-01T00-00-00-000Z"); got != "<STAMP-3>" {
		t.Errorf("late stamp = %q", got)
	}
}
