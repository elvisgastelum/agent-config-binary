package golden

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
	cases := map[string]string{
		filepath.Join(root, "home") + "/.claude/x":                       "<HOME>/.claude/x",
		filepath.Join(root, "project") + "/a":                            "<PROJECT>/a",
		filepath.Join(root, "bin") + ":" + root + "/other":               "<BIN>:<TMP>/other",
		strings.TrimPrefix(filepath.Join(root, "home"), "/") + "/backup": "<HOME>/backup",
	}
	for in, want := range cases {
		if got := n.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
	if got := n.Text("run " + filepath.Join(filepath.Dir(root), "ts", "dist", "cli.mjs")); got != "run "+filepath.Join("<TS>", "dist", "cli.mjs") {
		t.Errorf("ts dir: %q", got)
	}
	if got := n.Text(filepath.Join(filepath.Dir(root), "nodebin", "node")); got != "<NODE>" {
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
	want := filepath.Join("<HOME>", "f")
	if got := n.Text(filepath.Join(realResolved, "home", "f")); got != want {
		t.Errorf("resolved form: %q", got)
	}
	if got := n.Text(filepath.Join(link, "home", "f")); got != want {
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
	raw := []byte("path " + filepath.Join(root, "home") + "/x\n")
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

func TestDoctorWindowsPlaceholders(t *testing.T) {
	n := NewNormalizer(t.TempDir(), "", "", "", "")
	cases := map[string]string{
		"ok   git bash           found, C:\\Program Files\\Git\\usr\\bin\\bash.exe\n": "ok   git bash           found, <GIT_BASH_PATH>\n",
		`"detail": "found, C:\\Program Files\\Git\\bin\\bash.exe",`:                   `"detail": "found, <GIT_BASH_PATH>",`,
		"ok   sqlite             `python3 -m sqlite3` runs SELECT 1\n":                "ok   sqlite             `<SQLITE_RUNNER>` runs SELECT 1\n",
		`"detail": "` + "`py -3 -m sqlite3`" + ` runs SELECT 1"`:                      `"detail": "` + "`<SQLITE_RUNNER>`" + ` runs SELECT 1"`,
		"warn git bash           not found (looked for bash.exe)\n":                   "warn git bash           not found (looked for bash.exe)\n",
	}
	for in, want := range cases {
		if got := n.Text(in); got != want {
			t.Errorf("Text(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWindowsPathForms(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`C:\Users\me\Temp\agi-replay-1\home`, []string{
			`C:/Users/me/Temp/agi-replay-1/home`,
			`C:\\Users\\me\\Temp\\agi-replay-1\\home`,
			`C/Users/me/Temp/agi-replay-1/home`,
			`C\Users\me\Temp\agi-replay-1\home`,
			`C\\Users\\me\\Temp\\agi-replay-1\\home`,
		}},
		{`C:/Users/me/home`, []string{
			`C:\\Users\\me\\home`,
			`C/Users/me/home`,
			`C\Users\me\home`,
			`C\\Users\\me\\home`,
		}},
		{`\\server\share\dir`, []string{
			`//server/share/dir`,
			`\\\\server\\share\\dir`,
		}},
		{`/tmp/x`, []string{`\\tmp\\x`}},
		{`tmp`, nil},
		{``, nil},
	}
	for _, c := range cases {
		got := WindowsPathForms(c.in)
		if len(got) != len(c.want) {
			t.Errorf("WindowsPathForms(%q) = %q, want %q", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("WindowsPathForms(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}
