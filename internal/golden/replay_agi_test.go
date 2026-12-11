package golden

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
)

// recordFlag makes TestReplayRealAgi write what agi produced, per group, for hand review:
// go test ./internal/golden/ -run '^TestReplayRealAgi$' -args -record=<dir>
var recordFlag = flag.String("record", "", "directory to write the produced replay output into, per group, for hand review (the Windows goldens are recorded with it)")

// replayVersion is the version stamped into the binary built for the replay.
const replayVersion = "0.30.0-replay"

// agiRunner returns a RunFunc that executes the built agi binary in the sandbox.
func agiRunner(bin string) RunFunc {
	return func(env Env, args []string) (Result, error) {
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(bin, args...)
		cmd.Dir = env.Project
		cmd.Env = env.Vars()
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		res := Result{}
		if err := cmd.Run(); err != nil {
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) {
				return res, err
			}
			res.ExitCode = exitErr.ExitCode()
		}
		res.Stdout = stdout.String()
		res.Stderr = stderr.String()
		return res, nil
	}
}

// buildReplayAgi builds cmd/agi stamped with replayVersion into a test temp dir and returns
// the repository root and the binary path.
func buildReplayAgi(t *testing.T) (repo, bin string) {
	t.Helper()
	repo, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	name := "agi"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	bin = filepath.Join(t.TempDir(), name)
	build := exec.Command("go", "build",
		"-ldflags", "-X github.com/elvisgastelum/agent-config/internal/version.Version="+replayVersion,
		"-o", bin, "./cmd/agi")
	build.Dir = repo
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build agi: %v\n%s", err, out)
	}
	return repo, bin
}

// skipVerdict is the outcome judgeReplay assigns to one replayed scenario.
type skipVerdict int

const (
	// verdictPass means the scenario replays with no unlisted difference and is not skipped.
	verdictPass skipVerdict = iota
	// verdictSkip means a listed scenario still does not pass.
	verdictSkip
	// verdictFail means an unlisted scenario failed to replay or has unlisted differences.
	verdictFail
	// verdictStaleSkip means a listed scenario now passes, so its entry must be deleted.
	verdictStaleSkip
)

// judgeReplay decides pass, skip, fail or stale skip from the replaySkips entry (reason, skipped),
// the replay report and the replay error, and returns the message the test should print.
func judgeReplay(key, reason string, skipped bool, rep *Report, err error) (skipVerdict, string) {
	if err != nil {
		// A step cannot be set up when an earlier command was a stub that never wrote the
		// file an edit appends to; that counts as not passing. Any other error (the binary
		// does not start, the sandbox or seed fails) fails even a listed scenario.
		if skipped && errors.Is(err, ErrEditTargetMissing) {
			return verdictSkip, "not ported yet: " + reason + " (replay stopped: " + err.Error() + ")"
		}
		return verdictFail, err.Error()
	}
	if skipped {
		if rep.Err() == nil {
			return verdictStaleSkip, "stale skip: " + key + " now replays with no unlisted difference; delete its entry from replaySkips in replay_skips_test.go"
		}
		return verdictSkip, "not ported yet: " + reason
	}
	if rep.Err() != nil {
		return verdictFail, rep.String()
	}
	return verdictPass, ""
}

// TestJudgeReplay covers every (replaySkips entry, report, error) combination.
func TestJudgeReplay(t *testing.T) {
	clean := &Report{Scenario: "s"}
	dirty := &Report{Scenario: "s", Differences: []Difference{{Key: "s/1/stdout", Kind: "differs"}}}
	boom := errors.New("boom")
	missing := fmt.Errorf("s/02-edit: append to HOME/x: %w: %w", ErrEditTargetMissing, fs.ErrNotExist)
	const reason = "item not ported"

	tests := []struct {
		name        string
		skipped     bool
		rep         *Report
		err         error
		want        skipVerdict
		wantContain []string
	}{
		{"listed with missing edit target", true, nil, missing, verdictSkip, []string{reason, "replay stopped", "append to"}},
		{"listed with other error", true, nil, boom, verdictFail, []string{"boom"}},
		{"listed with unlisted difference", true, dirty, nil, verdictSkip, []string{reason}},
		{"listed and passing", true, clean, nil, verdictStaleSkip, []string{"stale skip", "g/s"}},
		{"unlisted with error", false, nil, boom, verdictFail, []string{"boom"}},
		{"unlisted with unlisted difference", false, dirty, nil, verdictFail, []string{"s/1/stdout"}},
		{"unlisted and passing", false, clean, nil, verdictPass, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := ""
			if tt.skipped {
				r = reason
			}
			got, msg := judgeReplay("g/s", r, tt.skipped, tt.rep, tt.err)
			if got != tt.want {
				t.Fatalf("verdict = %d, want %d (msg %q)", got, tt.want, msg)
			}
			for _, sub := range tt.wantContain {
				if !strings.Contains(msg, sub) {
					t.Errorf("message %q does not contain %q", msg, sub)
				}
			}
			if tt.want == verdictPass && msg != "" {
				t.Errorf("pass message = %q, want empty", msg)
			}
		})
	}
}

// TestReplayRealAgi replays every recorded scenario against the built agi with the real
// per-item differences. Scenarios that cannot pass yet are listed in replaySkips, which is
// enforced both ways: a listed scenario that passes fails as a stale skip, and an unlisted
// scenario that fails is a failure. On Windows, once testdata/golden/windows exists, it replays
// those goldens, which are Go's own hand-reviewed Windows output, with no differences list.
func TestReplayRealAgi(t *testing.T) {
	repo, bin := buildReplayAgi(t)
	goldenRoot := filepath.Join(repo, "testdata", "golden")
	winGoldens := false
	// A recording run (-record) replays the base goldens, so every step runs and is recorded.
	if runtime.GOOS == "windows" && *recordFlag == "" {
		if _, err := os.Stat(windowsGoldenRoot(repo)); err == nil {
			winGoldens = true
			goldenRoot = windowsGoldenRoot(repo)
		}
	}

	seen := map[string]bool{}
	for _, group := range windowsGoldenGroups {
		goldenDir := filepath.Join(goldenRoot, group)
		dirs, err := os.ReadDir(goldenDir)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range dirs {
			if !d.IsDir() || d.Name() == "_blobs" {
				continue
			}
			scenario := d.Name()
			key := group + "/" + scenario
			seen[key] = true
			t.Run(key, func(t *testing.T) {
				t.Parallel()
				// -record dumps what Go produced, for hand review.
				record := ""
				if *recordFlag != "" {
					record = filepath.Join(*recordFlag, group)
				}
				opts := Options{
					Record:         record,
					GoldenDir:      goldenDir,
					DifferencesDir: filepath.Join(repo, "testdata", "differences"),
					Scenario:       scenario,
					Run:            agiRunner(bin),
					Version:        replayVersion,
				}
				if winGoldens {
					opts.Differences = []Entry{}
					opts.SeedDir = filepath.Join(repo, "testdata", "golden", group)
				}
				rep, err := Replay(opts)
				reason, skipped := replaySkips[key]
				verdict, msg := judgeReplay(key, reason, skipped, rep, err)
				switch verdict {
				case verdictSkip:
					t.Skip(msg)
				case verdictStaleSkip:
					t.Error(msg)
					return
				case verdictFail:
					t.Fatal(msg)
				}
				if !winGoldens {
					for _, p := range checkDoctorOutput(goldenDir, rep) {
						t.Error(p)
					}
				}
				for _, dd := range rep.Differences {
					t.Logf("listed difference %s (%s): %s [decision: %s]", dd.Key, dd.Kind, dd.Entry.Reason, dd.Entry.Decision)
				}
			})
		}
	}

	keys := make([]string, 0, len(replaySkips))
	for key := range replaySkips {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if !seen[key] {
			t.Errorf("replaySkips names unknown scenario %s; delete it", key)
		}
		if replaySkips[key] == "" {
			t.Errorf("replaySkips entry %s has no reason", key)
		}
	}
}

// TestWindowsGoldensJustified proves every place the hand-reviewed Windows goldens differ from
// what Go produces on Linux and macOS is listed with a reason in a *-windows.yaml file. An
// unlisted difference fails its scenario; an entry is stale only when it matches no difference
// in any scenario, so one entry can cover a cause shared by many scenarios.
func TestWindowsGoldensJustified(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows goldens are replayed with no differences by TestReplayRealAgi")
	}
	repo, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	root := windowsGoldenRoot(repo)
	if _, err := os.Stat(root); err != nil {
		t.Skip("no Windows goldens recorded yet")
	}
	entries, err := WindowsDifferences(filepath.Join(repo, "testdata", "differences"))
	if err != nil {
		t.Fatal(err)
	}
	if entries == nil {
		entries = []Entry{}
	}
	repo, bin := buildReplayAgi(t)
	var mu sync.Mutex
	used := map[string]bool{}
	entryKey := func(e Entry) string { return e.File + "\x00" + e.Path }
	t.Run("scenarios", func(t *testing.T) {
		for _, group := range windowsGoldenGroups {
			goldenDir := filepath.Join(root, group)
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
					rep, err := Replay(Options{
						GoldenDir:   goldenDir,
						SeedDir:     filepath.Join(repo, "testdata", "golden", group),
						Canonical:   windowsCanonical,
						Differences: entries,
						Scenario:    scenario,
						Run:         agiRunner(bin),
						Version:     replayVersion,
					})
					if err != nil {
						t.Fatal(err)
					}
					// An entry is used when it matches any listed difference, not only the ones it
					// explains first: one file can differ for two listed causes (the launcher path
					// and the PowerShell matcher in settings.json).
					mu.Lock()
					for _, dd := range rep.Differences {
						for _, e := range entries {
							if e.inScope(rep.Scenario) && MatchPath(e.Path, dd.Key) {
								used[entryKey(e)] = true
							}
						}
					}
					mu.Unlock()
					if unlisted := rep.Unlisted(); len(unlisted) > 0 {
						t.Fatal((&Report{Scenario: rep.Scenario, Differences: unlisted}).String())
					}
					for _, dd := range rep.Differences {
						t.Logf("listed difference %s (%s): %s [decision: %s]", dd.Key, dd.Kind, dd.Entry.Reason, dd.Entry.Decision)
					}
				})
			}
		}
	})
	if t.Failed() {
		return
	}
	for _, e := range entries {
		if !used[entryKey(e)] {
			t.Errorf("stale entry %s: path %q matches no difference between the Windows goldens and Go's output here; delete it", e.File, e.Path)
		}
	}
}
