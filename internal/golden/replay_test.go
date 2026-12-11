package golden

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	fakeScenario = "fake-user-claude"
	fakeStdout   = "wrote %s/.claude/x.md\n"
)

type fakeCLI struct {
	stdout   string // replaces the default stdout when set
	skipExec bool   // do not write bin/run.sh
	extra    bool   // write an unexpected file
}

func (f fakeCLI) run(t *testing.T) RunFunc {
	return func(env Env, args []string) (Result, error) {
		if want := "install fake --runtime claude --yes"; strings.Join(args, " ") != want {
			t.Errorf("args = %q, want %q", args, want)
		}
		if !slices.Contains(env.Vars(), "HOME="+env.Home) {
			t.Errorf("Vars() = %q", env.Vars())
		}
		write := func(rel, content string, mode os.FileMode) {
			p := filepath.Join(env.Home, ".claude", rel)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(p, mode); err != nil {
				t.Fatal(err)
			}
		}
		write("x.md", "installed at "+env.Home+"\n", 0o644)
		if !f.skipExec {
			write("bin/run.sh", "#!/bin/sh\necho hi\n", 0o755)
		}
		if f.extra {
			write("extra.txt", "surprise\n", 0o644)
		}
		out := fmt.Sprintf(fakeStdout, env.Home)
		if f.stdout != "" {
			out = f.stdout
		}
		return Result{Stdout: out}, nil
	}
}

func opts(t *testing.T, fake fakeCLI, diffs string) Options {
	t.Helper()
	return Options{
		GoldenDir:      filepath.Join("testdata", "golden"),
		DifferencesDir: filepath.Join("testdata", "differences", diffs),
		Scenario:       fakeScenario,
		Run:            fake.run(t),
		Version:        "9.9.9",
	}
}

func replay(t *testing.T, o Options) *Report {
	t.Helper()
	rep, err := Replay(o)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestReplayPass(t *testing.T) {
	skipFakeOnWindows(t)
	rep := replay(t, opts(t, fakeCLI{}, "none"))
	if err := rep.Err(); err != nil {
		t.Fatal(err)
	}
	if len(rep.Differences) != 0 {
		t.Errorf("differences: %+v", rep.Differences)
	}
	Check(t, opts(t, fakeCLI{}, "none"))
}

func TestReplayListed(t *testing.T) {
	skipFakeOnWindows(t)
	rep := replay(t, opts(t, fakeCLI{stdout: "hello\n"}, "listed"))
	if err := rep.Err(); err != nil {
		t.Fatal(err)
	}
	if len(rep.Differences) != 1 || rep.Differences[0].Entry == nil {
		t.Fatalf("differences: %+v", rep.Differences)
	}
	if !strings.Contains(rep.String(), "Go prints a different greeting") {
		t.Errorf("String() lacks the reason: %s", rep.String())
	}
	Check(t, opts(t, fakeCLI{stdout: "hello\n"}, "listed"))
}

func TestReplayUnlisted(t *testing.T) {
	rep := replay(t, opts(t, fakeCLI{stdout: "hello\n"}, "none"))
	if rep.Err() == nil {
		t.Fatal("Err() is nil")
	}
	s := rep.String()
	for _, want := range []string{"fake-user-claude/01-apply/stdout", "@@ -1,1 +1,1 @@", "-wrote <HOME>/.claude/x.md", "+hello"} {
		if !strings.Contains(s, want) {
			t.Errorf("String() lacks %q:\n%s", want, s)
		}
	}
}

func TestReplayMissingAndExtra(t *testing.T) {
	rep := replay(t, opts(t, fakeCLI{skipExec: true, extra: true}, "none"))
	kinds := map[string]string{}
	for _, d := range rep.Differences {
		kinds[d.Key] = d.Kind
	}
	want := map[string]string{
		"fake-user-claude/01-apply/HOME/.claude/bin":        "missing",
		"fake-user-claude/01-apply/HOME/.claude/bin/run.sh": "missing",
		"fake-user-claude/01-apply/HOME/.claude/extra.txt":  "extra",
	}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Errorf("kinds = %v, want %v", kinds, want)
	}
	if rep.Err() == nil {
		t.Error("Err() is nil")
	}
}

func TestReplayStale(t *testing.T) {
	skipFakeOnWindows(t)
	rep := replay(t, opts(t, fakeCLI{}, "stale"))
	if len(rep.Stale) != 1 || rep.Stale[0].Path != "fake-user-claude/01-apply/stdout" {
		t.Fatalf("stale: %+v", rep.Stale)
	}
	if rep.Err() == nil || !strings.Contains(rep.String(), "delete it") {
		t.Errorf("Err() = %v", rep.Err())
	}
	other := replay(t, opts(t, fakeCLI{}, "other-scope"))
	if err := other.Err(); err != nil || len(other.Stale) != 0 {
		t.Errorf("other-scope entry reported: %v %+v", err, other.Stale)
	}
}

func TestReplayPathNormalisation(t *testing.T) {
	var sym string
	run := func(env Env, _ []string) (Result, error) {
		real, err := filepath.EvalSymlinks(env.Home)
		if err != nil {
			return Result{}, err
		}
		sym = real
		if runtime.GOOS == "darwin" && real == env.Home {
			t.Errorf("EvalSymlinks(%q) did not leave the symlink form", env.Home)
		}
		return Result{Stdout: env.Home + "\n" + real + "\n" + strings.TrimPrefix(env.Home, "/") + "\n"}, nil
	}
	Check(t, Options{
		GoldenDir:      filepath.Join("testdata", "golden"),
		DifferencesDir: filepath.Join("testdata", "differences", "none"),
		Scenario:       "fake-user-paths",
		Run:            run,
	})
	if runtime.GOOS != "darwin" {
		t.Logf("symlink form %q equals the sandbox path on %s", sym, runtime.GOOS)
	}
}

func TestReplayRunError(t *testing.T) {
	o := opts(t, fakeCLI{}, "none")
	o.Run = func(Env, []string) (Result, error) { return Result{}, fmt.Errorf("boom") }
	if _, err := Replay(o); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("err = %v", err)
	}
}

func TestLoadDifferences(t *testing.T) {
	root := filepath.Join("testdata", "differences")
	entries, err := LoadDifferences(filepath.Join(root, "listed"))
	if err != nil || len(entries) != 1 || entries[0].Decision != "parity" || entries[0].File == "" {
		t.Errorf("listed: %+v, %v", entries, err)
	}
	if entries, err := LoadDifferences(filepath.Join(root, "missing-dir")); err != nil || entries != nil {
		t.Errorf("missing dir: %+v, %v", entries, err)
	}
	for _, name := range []string{"bad-reason", "bad-field"} {
		if _, err := LoadDifferences(filepath.Join(root, name)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("differences:\n  - path: \"a/[\"\n    reason: r\n    decision: d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDifferences(dir); err == nil {
		t.Error("invalid pattern: no error")
	}
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if entries, err := LoadDifferences(dir); err != nil || len(entries) != 0 {
		t.Errorf("empty file: %+v, %v", entries, err)
	}
}

func TestLoadDifferencesGOOS(t *testing.T) {
	const body = "differences:\n  - path: a/b\n    reason: r\n    decision: d\n"
	load := func(t *testing.T, head, osName string) ([]Entry, error) {
		t.Helper()
		old := goos
		goos = osName
		t.Cleanup(func() { goos = old })
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(head+body), 0o644); err != nil {
			t.Fatal(err)
		}
		return LoadDifferences(dir)
	}
	if entries, err := load(t, "", "linux"); err != nil || len(entries) != 1 {
		t.Errorf("no goos: %+v, %v", entries, err)
	}
	if entries, err := load(t, "goos: [windows, linux]\n", "linux"); err != nil || len(entries) != 1 {
		t.Errorf("matching goos: %+v, %v", entries, err)
	}
	if entries, err := load(t, "goos: [windows]\n", "linux"); err != nil || len(entries) != 0 {
		t.Errorf("other goos: %+v, %v", entries, err)
	}
	if _, err := load(t, "goos: [plan9]\n", "linux"); err == nil || !strings.Contains(err.Error(), "plan9") {
		t.Errorf("invalid goos: err = %v", err)
	}
	if _, err := load(t, "goos: [plan9]\n", "plan9"); err == nil {
		t.Error("invalid goos on a matching OS: no error")
	}
}

func TestWindowsDifferences(t *testing.T) {
	const body = "differences:\n  - path: %s\n    reason: r\n    decision: d\n"
	dir := t.TempDir()
	for name, head := range map[string]string{"plain": "", "win": "goos: [windows]\n", "both": "goos: [linux, windows]\n"} {
		content := head + fmt.Sprintf(body, name+"/x")
		if err := os.WriteFile(filepath.Join(dir, name+".yaml"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// dir/windows holds entries only the Windows cross-check reads; they come first.
	if err := os.Mkdir(filepath.Join(dir, "windows"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "windows", "sub.yaml"), []byte("goos: [windows]\n"+fmt.Sprintf(body, "sub/x")), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := WindowsDifferences(dir)
	if err != nil || len(entries) != 2 || entries[0].Path != "sub/x" || entries[1].Path != "win/x" {
		t.Errorf("entries = %+v, err = %v", entries, err)
	}
	// LoadDifferences on Windows loads the goos files here but never dir/windows.
	saved := goos
	goos = "windows"
	t.Cleanup(func() { goos = saved })
	loaded, err := LoadDifferences(dir)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, e := range loaded {
		paths = append(paths, e.Path)
	}
	slices.Sort(paths)
	if want := []string{"both/x", "plain/x", "win/x"}; !slices.Equal(paths, want) {
		t.Errorf("LoadDifferences on windows = %v, want %v", paths, want)
	}
	if entries, err := WindowsDifferences(filepath.Join(dir, "missing")); err != nil || entries != nil {
		t.Errorf("missing dir: %+v, %v", entries, err)
	}
}

func TestMatchPath(t *testing.T) {
	cases := []struct {
		pattern, key string
		want         bool
	}{
		{"a/b/c", "a/b/c", true},
		{"a/b/c", "a/b", false},
		{"a/b", "a/b/c", false},
		{"a/*/c", "a/b/c", true},
		{"a/*/c", "a/b/d/c", false},
		{"a/b*", "a/bcd", true},
		{"a/**", "a", true},
		{"a/**", "a/b/c/d", true},
		{"a/**/c", "a/c", true},
		{"a/**/c", "a/x/y/c", true},
		{"a/**/c", "a/x/y/d", false},
		{"**", "a/b", true},
		{"**/stdout", "s/01-apply/stdout", true},
		{"**/HOME/**", "s/01/HOME/.claude/x", true},
		{"s/01/HOME/.claude/[xy].md", "s/01/HOME/.claude/x.md", true},
		{"a/[", "a/b", false},
	}
	for _, c := range cases {
		if got := MatchPath(c.pattern, c.key); got != c.want {
			t.Errorf("MatchPath(%q, %q) = %v, want %v", c.pattern, c.key, got, c.want)
		}
	}
}

func TestUnifiedDiff(t *testing.T) {
	cases := []struct{ name, a, b, want string }{
		{"equal", "a\nb\n", "a\nb\n", ""},
		{"change", "a\nb\nc\n", "a\nX\nc\n", "--- a\n+++ b\n@@ -1,3 +1,3 @@\n a\n-b\n+X\n c\n"},
		{"add to empty", "", "x\ny\n", "--- a\n+++ b\n@@ -0,0 +1,2 @@\n+x\n+y\n"},
		{"remove all", "x\n", "", "--- a\n+++ b\n@@ -1,1 +0,0 @@\n-x\n"},
		{"no newline", "a\nb", "a\nb\n", "--- a\n+++ b\n@@ -1,2 +1,2 @@\n a\n-b\n\\ No newline at end of file\n+b\n"},
		{"context limit", "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "1\n2\n3\n4\nX\n6\n7\n8\n9\n", "--- a\n+++ b\n@@ -2,7 +2,7 @@\n 2\n 3\n 4\n-5\n+X\n 6\n 7\n 8\n"},
		{"two hunks", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n", "X\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\nY\n",
			"--- a\n+++ b\n@@ -1,4 +1,4 @@\n-1\n+X\n 2\n 3\n 4\n@@ -9,4 +9,4 @@\n 9\n 10\n 11\n-12\n+Y\n"},
	}
	for _, c := range cases {
		if got := UnifiedDiff("a", "b", c.a, c.b); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestRealGoldensLoad(t *testing.T) {
	repo, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(repo, "testdata", "golden", "base")
	dirs, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, d := range dirs {
		if !d.IsDir() || d.Name() == "_blobs" {
			continue
		}
		n++
		scDir := filepath.Join(base, d.Name())
		sc, err := loadScenario(scDir)
		if err != nil {
			t.Fatal(err)
		}
		steps, err := os.ReadDir(scDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range steps {
			if !s.IsDir() {
				continue
			}
			text, ok, err := readOptional(filepath.Join(scDir, s.Name(), "tree.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				continue
			}
			if _, err := parseTree(text); err != nil {
				t.Errorf("%s/%s: %v", d.Name(), s.Name(), err)
			}
		}
		root := t.TempDir()
		env := Env{Root: root, Home: filepath.Join(root, "home"), Project: filepath.Join(root, "project"), Bin: filepath.Join(root, "bin")}
		for _, p := range []string{env.Home, env.Project, env.Bin} {
			if err := os.Mkdir(p, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		r := &replayer{opts: Options{Scenario: d.Name()}, scDir: scDir, blobs: filepath.Join(base, "_blobs"), seedScDir: scDir, seedBlobs: filepath.Join(base, "_blobs"), env: env, paths: denormalizer(env), norm: NewNormalizer(root, "", "", "", "")}
		if err := r.materialiseSeed(sc.Seed); err != nil {
			t.Errorf("%s: %v", d.Name(), err)
		}
	}
	if n == 0 {
		t.Fatal("no scenarios found")
	}
}

func TestRemoveSandboxReadOnlyDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no POSIX directory permissions: a read-only directory does not stop writes")
	}
	base := t.TempDir()
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(outside, 0o700) })
	root := filepath.Join(base, "sandbox")
	ro := filepath.Join(root, "ro")
	locked := filepath.Join(ro, "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ro, "f"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := removeSandbox(root); err != nil {
		t.Fatalf("removeSandbox: %v", err)
	}
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("sandbox still exists: %v", err)
	}
	info, err := os.Stat(outside)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o500 {
		t.Fatalf("outside dir mode changed to %o", info.Mode().Perm())
	}
}

func TestReplayRecord(t *testing.T) {
	skipFakeOnWindows(t)
	rec := t.TempDir()
	o := opts(t, fakeCLI{}, "none")
	o.Record = rec
	if err := replay(t, o).Err(); err != nil {
		t.Fatal(err)
	}
	step := filepath.Join(rec, fakeScenario, "01-apply")
	for _, name := range []string{"cmd", "stdout", "stderr", "exit_code", "tree.txt"} {
		if _, err := os.Stat(filepath.Join(step, name)); err != nil {
			t.Errorf("recorded %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(rec, fakeScenario, "scenario.json")); err != nil {
		t.Error(err)
	}
	blobs, err := os.ReadDir(filepath.Join(rec, "_blobs"))
	if err != nil || len(blobs) == 0 {
		t.Fatalf("_blobs: %v, %d entries", err, len(blobs))
	}
	got, err := os.ReadFile(filepath.Join(step, "stdout"))
	if err != nil || string(got) != "wrote <HOME>/.claude/x.md\n" {
		t.Errorf("stdout = %q, %v", got, err)
	}
	back := opts(t, fakeCLI{}, "none")
	back.GoldenDir = rec
	rep := replay(t, back)
	if len(rep.Differences) != 0 {
		t.Errorf("replaying the recording differs: %+v", rep.Differences)
	}
	if err := rep.Err(); err != nil {
		t.Error(err)
	}
}

// skipFakeOnWindows skips a test that replays the fake scenarios in testdata/golden: they record
// a 0755 script and POSIX paths, and Windows reports no exec bit. TestReplayRealAgi covers the
// replay on Windows against testdata/golden/windows.
func skipFakeOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake scenario records bin/run.sh as 0755 and POSIX stdout paths; Windows reports the file as 0644 and prints backslash paths, so the Linux golden cannot be compared")
	}
}
