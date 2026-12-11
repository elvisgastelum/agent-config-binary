package golden

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// windowsGoldenGroups are the golden groups that have a Windows counterpart.
var windowsGoldenGroups = []string{"base", "seeded", "cli", "handoff"}

// windowsGoldenRoot is the directory holding the Windows goldens, one dir per group.
func windowsGoldenRoot(repo string) string {
	return filepath.Join(repo, "testdata", "golden", "windows")
}

// windowsPendingSteps maps a step dir name pattern (path.Match) to why the step has no Windows
// golden yet. Only steps that run `agent-config doctor` are pending.
var windowsPendingSteps = map[string]string{
	"*-doctor*": "Windows doctor output changes in RIG-107 (PR #94); the Windows doctor steps are recorded after it merges",
}

// pendingStep reports whether step is pending: its name matches a windowsPendingSteps key and
// its cmd runs the doctor subcommand.
func pendingStep(stepName, cmd string) (reason string, ok bool) {
	fields := strings.Fields(cmd)
	if len(fields) < 2 || fields[0] != "agent-config" || fields[1] != "doctor" {
		return "", false
	}
	for pattern, reason := range windowsPendingSteps {
		if m, err := path.Match(pattern, stepName); err == nil && m {
			return reason, true
		}
	}
	return "", false
}

func TestPendingStep(t *testing.T) {
	cases := []struct {
		step, cmd string
		want      bool
	}{
		{"07-doctor", "agent-config doctor\n", true},
		{"07-doctor-json", "agent-config doctor --json", true},
		{"12-help-doctor", "agent-config help doctor", false},
		{"03-doctor", "agent-config apply", false},
		{"03-apply", "agent-config doctor", false},
		{"03-doctor", "", false},
	}
	for _, c := range cases {
		reason, ok := pendingStep(c.step, c.cmd)
		if ok != c.want || (ok && reason == "") {
			t.Errorf("pendingStep(%q, %q) = %q, %v; want %v", c.step, c.cmd, reason, ok, c.want)
		}
	}
}

// subDirs lists the directory names under dir, without _blobs.
func subDirs(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("read %s: %v", dir, err)
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "_blobs" {
			names = append(names, e.Name())
		}
	}
	return names
}

func readFileIfExists(t *testing.T, p string) ([]byte, bool) {
	t.Helper()
	data, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return nil, false
	}
	if err != nil {
		t.Errorf("read %s: %v", p, err)
		return nil, false
	}
	return data, true
}

// TestWindowsGoldensComplete checks the Windows goldens cover every scenario and step of the
// base goldens, copy their commands and edits byte for byte, and have every blob they name.
func TestWindowsGoldensComplete(t *testing.T) {
	repo, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	winRoot := windowsGoldenRoot(repo)
	if _, err := os.Stat(winRoot); err != nil {
		t.Skip("no Windows goldens recorded yet")
	}
	for _, group := range windowsGoldenGroups {
		baseDir := filepath.Join(repo, "testdata", "golden", group)
		winDir := filepath.Join(winRoot, group)
		baseScenarios := subDirs(t, baseDir)
		winScenarios := subDirs(t, winDir)
		for _, sc := range winScenarios {
			if !slices.Contains(baseScenarios, sc) {
				t.Errorf("%s/%s: Windows scenario has no base counterpart", group, sc)
			}
		}
		for _, sc := range baseScenarios {
			key := group + "/" + sc
			if !slices.Contains(winScenarios, sc) {
				t.Errorf("%s: missing from the Windows goldens", key)
				continue
			}
			baseSc, winSc := filepath.Join(baseDir, sc), filepath.Join(winDir, sc)
			baseJSON, _ := readFileIfExists(t, filepath.Join(baseSc, "scenario.json"))
			winJSON, ok := readFileIfExists(t, filepath.Join(winSc, "scenario.json"))
			if !ok || !bytes.Equal(baseJSON, winJSON) {
				t.Errorf("%s: scenario.json is missing or differs from the base", key)
			}
			baseSteps, winSteps := subDirs(t, baseSc), subDirs(t, winSc)
			for _, st := range winSteps {
				if !slices.Contains(baseSteps, st) {
					t.Errorf("%s/%s: Windows step has no base counterpart", key, st)
				}
			}
			for _, st := range baseSteps {
				stKey := key + "/" + st
				baseCmd, _ := readFileIfExists(t, filepath.Join(baseSc, st, "cmd"))
				_, pending := pendingStep(st, string(baseCmd))
				has := slices.Contains(winSteps, st)
				switch {
				case pending && has:
					t.Errorf("%s: step is listed in windowsPendingSteps but is recorded; remove the pending entry", stKey)
				case pending:
				case !has:
					t.Errorf("%s: missing from the Windows goldens", stKey)
				default:
					for _, name := range []string{"cmd", "edits.json"} {
						b, bok := readFileIfExists(t, filepath.Join(baseSc, st, name))
						w, wok := readFileIfExists(t, filepath.Join(winSc, st, name))
						if bok != wok || !bytes.Equal(b, w) {
							t.Errorf("%s/%s: differs from the base", stKey, name)
						}
					}
				}
			}
			for _, st := range winSteps {
				text, ok := readFileIfExists(t, filepath.Join(winSc, st, "tree.txt"))
				if !ok {
					continue
				}
				lines, err := parseTree(string(text))
				if err != nil {
					t.Errorf("%s/%s/tree.txt: %v", key, st, err)
					continue
				}
				for _, l := range lines {
					if l.kind != "file" {
						continue
					}
					if _, err := os.Stat(filepath.Join(winDir, "_blobs", l.sha)); err != nil {
						t.Errorf("%s/%s/tree.txt: %s: blob %s is missing from %s/_blobs", key, st, l.path, l.sha, group)
					}
				}
			}
		}
	}
}

// windowsCanonicalKeys are the items whose text TestWindowsGoldensJustified compares with path
// separators set aside: what agi prints and the manifest it records.
var windowsCanonicalKeys = []string{"stdout", "stderr", "manifest.json", "HOME/.local/state/agent-config/manifest.json"}

// backupMirrorRe matches a backup stamp followed by a mirrored sandbox path, after separators
// are set to /: Windows mirrors C:\x as <stamp>\C\x, which normalises to <STAMP>/<HOME>.
var backupMirrorRe = regexp.MustCompile(`(<STAMP(?:-\d+)?>)/(<HOME>|<PROJECT>|<TMP>|<BIN>)`)

// windowsCanonical sets aside the two path differences every Windows scenario has, in the text
// of windowsCanonicalKeys only: backslash separators (JSON-escaped or not) become /, and the
// Windows backup layout <STAMP>/<HOME> becomes the POSIX <STAMP><HOME>. Both the Windows golden
// and Go's Linux output go through it, so any other difference stays visible and must be listed.
// testdata/differences/windows/paths-windows.yaml documents the two rules.
func windowsCanonical(key, text string) string {
	if !slices.Contains(windowsCanonicalKeys, key) {
		return text
	}
	text = strings.ReplaceAll(text, `\\`, "/")
	text = strings.ReplaceAll(text, `\`, "/")
	return backupMirrorRe.ReplaceAllString(text, "$1$2")
}

func TestWindowsCanonical(t *testing.T) {
	cases := []struct{ key, in, want string }{
		{"stdout", `create ~\.claude\settings.json`, "create ~/.claude/settings.json"},
		{"manifest.json", `"path": "<HOME>\\.claude\\x"`, `"path": "<HOME>/.claude/x"`},
		{"stdout", `saved to <HOME>\.local\state\agent-config\backups\<STAMP-2>\<HOME>\.claude\x`, "saved to <HOME>/.local/state/agent-config/backups/<STAMP-2><HOME>/.claude/x"},
		{"HOME/.claude/settings.json", `a\b`, `a\b`},
	}
	for _, c := range cases {
		if got := windowsCanonical(c.key, c.in); got != c.want {
			t.Errorf("windowsCanonical(%q, %q) = %q, want %q", c.key, c.in, got, c.want)
		}
	}
}
