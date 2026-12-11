package golden

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var realStampRe = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z`)

// playback is a generic fake CLI that replays one recorded scenario: each Run consumes the
// next step with a cmd, checks the arguments and rebuilds the recorded tree and output.
type playback struct {
	t       *testing.T
	golden  string
	scDir   string
	steps   []string
	next    int
	mu      sync.Mutex
	stamps  map[string]string
	started bool
	fresh   int
}

func newPlayback(t *testing.T, goldenDir, scenario string) *playback {
	t.Helper()
	scDir := filepath.Join(goldenDir, scenario)
	dirs, err := os.ReadDir(scDir)
	if err != nil {
		t.Fatal(err)
	}
	p := &playback{t: t, golden: goldenDir, scDir: scDir, stamps: map[string]string{}}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		if _, err := os.Stat(filepath.Join(scDir, d.Name(), "cmd")); err == nil {
			p.steps = append(p.steps, d.Name())
		}
	}
	return p
}

// seedStamps maps the stamps already in the sandbox, ascending, to <STAMP>, <STAMP-2>, ...
func (p *playback) seedStamps(env Env) {
	set := map[string]bool{}
	for _, root := range []string{env.Home, env.Project} {
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil {
				for _, st := range realStampRe.FindAllString(path, -1) {
					set[st] = true
				}
			}
			return nil
		})
	}
	var all []string
	for st := range set {
		all = append(all, st)
	}
	sort.Strings(all)
	for i, st := range all {
		tok := "<STAMP>"
		if i > 0 {
			tok = fmt.Sprintf("<STAMP-%d>", i+1)
		}
		p.stamps[tok] = st
	}
}

func (p *playback) denorm(env Env, s string) string {
	s = strings.NewReplacer("<HOME>", env.Home, "<PROJECT>", env.Project, "<BIN>", env.Bin, "<TMP>", env.Root).Replace(s)
	return stampTokenRe.ReplaceAllStringFunc(s, func(tok string) string {
		if st, ok := p.stamps[tok]; ok {
			return st
		}
		p.fresh++
		st := fmt.Sprintf("2026-06-01T00-00-%02d-%03dZ", p.fresh/1000, p.fresh%1000)
		p.stamps[tok] = st
		return st
	})
}

func (p *playback) read(step, name string) string {
	data, err := os.ReadFile(filepath.Join(p.scDir, step, name))
	if err != nil {
		return ""
	}
	return string(data)
}

func wipe(dir string) error {
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (p *playback) run(env Env, args []string) (Result, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t := p.t
	if !p.started {
		p.started = true
		p.seedStamps(env)
	}
	if p.next >= len(p.steps) {
		return Result{}, fmt.Errorf("unexpected extra command %q", args)
	}
	step := p.steps[p.next]
	p.next++
	want := strings.Fields(p.denorm(env, p.read(step, "cmd")))
	if len(want) > 0 && want[0] == "agent-config" {
		want = want[1:]
	}
	if !slices.Equal(args, want) {
		t.Errorf("%s: args = %q, want %q", step, args, want)
	}
	res := Result{Stdout: p.denorm(env, p.read(step, "stdout")), Stderr: p.denorm(env, p.read(step, "stderr"))}
	res.ExitCode, _ = strconv.Atoi(strings.TrimSpace(p.read(step, "exit_code")))
	treeText, err := os.ReadFile(filepath.Join(p.scDir, step, "tree.txt"))
	if err != nil {
		return res, nil
	}
	lines, err := parseTree(string(treeText))
	if err != nil {
		return res, err
	}
	for _, d := range []string{env.Home, env.Project} {
		if err := wipe(d); err != nil {
			return res, err
		}
	}
	for _, l := range lines {
		path := p.denorm(env, l.path)
		var host string
		switch {
		case strings.HasPrefix(path, "HOME/"):
			host = filepath.Join(env.Home, filepath.FromSlash(path[len("HOME/"):]))
		case strings.HasPrefix(path, "PROJECT/"):
			host = filepath.Join(env.Project, filepath.FromSlash(path[len("PROJECT/"):]))
		default:
			return res, fmt.Errorf("bad tree path %q", path)
		}
		if err := os.MkdirAll(filepath.Dir(host), 0o755); err != nil {
			return res, err
		}
		switch l.kind {
		case "dir":
			err = os.MkdirAll(host, 0o755)
		case "symlink":
			err = os.Symlink(p.denorm(env, l.target), host)
		default:
			var blob []byte
			if blob, err = os.ReadFile(filepath.Join(p.golden, "_blobs", l.sha)); err != nil {
				return res, err
			}
			mode := os.FileMode(0o644)
			if l.mode == "0755" {
				mode = 0o755
			}
			if err = os.WriteFile(host, []byte(p.denorm(env, string(blob))), mode); err == nil {
				err = os.Chmod(host, mode)
			}
		}
		if err != nil {
			return res, err
		}
	}
	return res, nil
}

// windowsBackupTreeScenarios are the scenarios whose golden tree holds a backup of an absolute
// path under the stamp directory.
var windowsBackupTreeScenarios = map[string]bool{
	"seeded-user-edited":                true,
	"model-ladder-user-claude-existing": true,
	"seeded-existing-backups":           true,
}

var (
	noteFileModesRe = regexp.MustCompile(`^golden file (\d+), go file (\d+)$`)
	noteSymlinksRe  = regexp.MustCompile(`^golden symlink -> (.*), go symlink -> (.*)$`)
)

// windowsOnlyDifference reports a difference that is only the exec bit Windows does not have
// (the write bit, mode&0o200, must still agree) or a symlink target that differs only in its
// path separators.
func windowsOnlyDifference(d Difference) bool {
	if m := noteFileModesRe.FindStringSubmatch(d.Note); m != nil {
		g, gerr := strconv.ParseUint(m[1], 8, 32)
		w, werr := strconv.ParseUint(m[2], 8, 32)
		return gerr == nil && werr == nil && g&0o200 == w&0o200
	}
	m := noteSymlinksRe.FindStringSubmatch(d.Note)
	return m != nil && filepath.ToSlash(m[1]) == filepath.ToSlash(m[2])
}

// TestReplayRecordedGroups replays every recorded scenario against a playback fake that
// reproduces the recorded outputs and trees, so the replayer itself must show no difference.
func TestReplayRecordedGroups(t *testing.T) {
	repo, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"base", "seeded", "cli", "handoff"} {
		goldenDir := filepath.Join(repo, "testdata", "golden", group)
		dirs, err := os.ReadDir(goldenDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range dirs {
			if !d.IsDir() || d.Name() == "_blobs" {
				continue
			}
			scenario := d.Name()
			t.Run(group+"/"+scenario, func(t *testing.T) {
				t.Parallel()
				if runtime.GOOS == "windows" && windowsBackupTreeScenarios[scenario] {
					t.Skip("the golden tree stores backups under <STAMP>/<absolute home path>; denormalised on Windows that is <STAMP>/C:\\Users\\..., and the playback cannot mkdir a directory named C: inside the stamp dir")
				}
				pb := newPlayback(t, goldenDir, scenario)
				rep, err := Replay(Options{
					GoldenDir:      goldenDir,
					DifferencesDir: filepath.Join("testdata", "differences", "none"),
					Scenario:       scenario,
					Run:            pb.run,
				})
				if err != nil {
					t.Fatal(err)
				}
				if runtime.GOOS == "windows" {
					// Windows reports no exec bit and writes symlink targets with backslashes;
					// drop those two kinds of difference and keep every other one.
					kept := rep.Differences[:0]
					for _, d := range rep.Differences {
						if !windowsOnlyDifference(d) {
							kept = append(kept, d)
						}
					}
					rep.Differences = kept
				}
				if rep.Err() != nil || len(rep.Differences) != 0 || len(rep.Stale) != 0 {
					t.Error(rep.String())
				}
				if pb.next != len(pb.steps) {
					t.Errorf("ran %d of %d commands", pb.next, len(pb.steps))
				}
			})
		}
	}
}

// TestReplayStampGroups replays a step that writes two backups at distinct stamps, which the
// golden shows under one shared token.
func TestReplayStampGroups(t *testing.T) {
	skipFakeOnWindows(t)
	const backups = ".local/state/agent-config/backups"
	writeBackup := func(env Env, stamp, name string) {
		dir := filepath.Join(env.Home, backups, stamp)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.TrimSuffix(name, ".txt")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(env Env, args []string) (Result, error) {
		prefix := filepath.Join(env.Home, backups)
		switch strings.Join(args, " ") {
		case "backup a b":
			var seeded string
			entries, err := os.ReadDir(prefix)
			if err != nil {
				return Result{}, err
			}
			for _, e := range entries {
				if _, err := os.Stat(filepath.Join(prefix, e.Name(), "old.txt")); err == nil {
					seeded = e.Name()
				}
			}
			writeBackup(env, "2026-05-01T00-00-00-001Z", "a.txt")
			writeBackup(env, "2026-05-01T00-00-00-002Z", "b.txt")
			return Result{Stdout: fmt.Sprintf("backup %s/2026-05-01T00-00-00-001Z/a.txt\nbackup %s/2026-05-01T00-00-00-002Z/b.txt\nkept %s/%s/old.txt\n", prefix, prefix, prefix, seeded)}, nil
		case "backup c":
			writeBackup(env, "2026-05-01T00-00-00-003Z", "c.txt")
			return Result{Stdout: fmt.Sprintf("backup %s/2026-05-01T00-00-00-003Z/c.txt\n", prefix)}, nil
		}
		t.Errorf("unexpected args %q", args)
		return Result{}, nil
	}
	rep := replay(t, Options{
		GoldenDir:      filepath.Join("testdata", "golden"),
		DifferencesDir: filepath.Join("testdata", "differences", "none"),
		Scenario:       "fake-stamps",
		Run:            run,
	})
	if len(rep.Differences) != 0 || rep.Err() != nil {
		t.Error(rep.String())
	}
}

func TestStampFor(t *testing.T) {
	n := NewNormalizer(t.TempDir(), "", "", "", "")
	n.LearnStamps("x 2026-05-01T00-00-00-002Z y 2026-05-01T00-00-00-001Z")
	if got, ok := n.StampFor("<STAMP>"); !ok || got != "2026-05-01T00-00-00-001Z" {
		t.Errorf("StampFor(<STAMP>) = %q, %v", got, ok)
	}
	if got, ok := n.StampFor("<STAMP-9>"); ok {
		t.Errorf("StampFor(<STAMP-9>) = %q, want none", got)
	}
}

// TestApplyEdits checks edits.json: overwrite with parents, append, and append to a missing file.
func TestApplyEdits(t *testing.T) {
	root := t.TempDir()
	env := Env{Root: root, Home: filepath.Join(root, "home"), Project: filepath.Join(root, "project"), Bin: filepath.Join(root, "bin")}
	for _, p := range []string{env.Home, env.Project, env.Bin} {
		if err := os.Mkdir(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := &replayer{env: env, paths: denormalizer(env), norm: NewNormalizer(root, "", "", "", "")}
	step := t.TempDir()
	write := func(edits []editJSON) {
		data, _ := json.Marshal(edits)
		if err := os.WriteFile(filepath.Join(step, "edits.json"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write([]editJSON{{"PROJECT/sub/a.txt", "one at <HOME>\n", false}, {"PROJECT/sub/a.txt", "two\n", true}})
	if err := r.applyEdits(step); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(env.Project, "sub", "a.txt"))
	if err != nil || string(got) != "one at "+env.Home+"\ntwo\n" {
		t.Errorf("a.txt = %q, %v", got, err)
	}
	write([]editJSON{{"HOME/missing.txt", "x", true}})
	err = fmt.Errorf("s/02: %w", r.applyEdits(step))
	if !errors.Is(err, ErrEditTargetMissing) || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("append to a missing file: %v, want ErrEditTargetMissing wrapping fs.ErrNotExist", err)
	}
}
