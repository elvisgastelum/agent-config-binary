package commit_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/commit"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const goldenBase = "../../../testdata/golden/base"

type treeFile struct {
	mode string
	sha  string
}

// readTree returns the files of a tree.txt by their HOME/ or PROJECT/ path; directories are
// left out.
func readTree(t *testing.T, scenario, step string) map[string]treeFile {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(goldenBase, scenario, step, "tree.txt"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]treeFile{}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 3 {
			files[f[0]] = treeFile{mode: f[1], sha: f[2]}
		}
	}
	return files
}

// jsonPath escapes the backslashes of a Windows path for a JSON string; it is the identity for
// the forward-slash paths of Linux and macOS.
func jsonPath(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }

func blob(t *testing.T, sha, home, project string, asJSON bool) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenBase, "_blobs", sha))
	if err != nil {
		t.Fatal(err)
	}
	if asJSON {
		home, project = jsonPath(home), jsonPath(project)
	}
	return strings.NewReplacer("<HOME>", home, "<PROJECT>", project).Replace(string(b))
}

func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	ctx := func(s string) string { return s[max(i-30, 0):min(i+30, len(s))] }
	return "first difference at byte " + strconv.Itoa(i) + ":\n  golden: " + strconv.Quote(ctx(want)) + "\n  go:     " + strconv.Quote(ctx(got))
}

// compareTree checks the produced files under home and project against a golden tree. The
// file at tree path settings goes to checkSettings instead of a byte comparison.
func compareTree(t *testing.T, step string, tree map[string]treeFile, home, project, settings string, checkSettings func(want, got string)) {
	t.Helper()
	realPath := func(p string) string {
		if rest, ok := strings.CutPrefix(p, "HOME/"); ok {
			return filepath.Join(home, rest)
		}
		return filepath.Join(project, strings.TrimPrefix(p, "PROJECT/"))
	}
	skipped := func(p string) bool {
		return p == "HOME/.config/agent-config/config.json" || p == "HOME/.local/state/agent-config/manifest.json" ||
			strings.Contains(p, "/.claude/hooks/")
	}
	for p, f := range tree {
		if skipped(p) {
			continue
		}
		got, err := os.ReadFile(realPath(p))
		if err != nil {
			t.Errorf("%s %s: %v", step, p, err)
			continue
		}
		want := blob(t, f.sha, home, project, strings.HasSuffix(p, ".json"))
		if p == settings {
			checkSettings(want, string(got))
			continue
		}
		if string(got) != want {
			t.Errorf("%s %s: %s", step, p, firstDiff(string(got), want))
		}
		info, err := os.Stat(realPath(p))
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "windows" {
			continue // Windows reports 0666 for writable files and has no exec bit; contents are still compared
		}
		if mode := "0" + strconv.FormatUint(uint64(info.Mode().Perm()), 8); mode != f.mode {
			t.Errorf("%s %s: mode %s, golden %s", step, p, mode, f.mode)
		}
	}
	// Only the apply step skips the shim dir (its bytes are not in the golden); uninstall must
	// leave nothing behind, so it is compared too.
	shimDir := filepath.Join(home, ".local", "share", "agent-config", "bin")
	for _, root := range []struct{ dir, prefix string }{{home, "HOME/"}, {project, "PROJECT/"}} {
		err := filepath.WalkDir(root.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || (step == "01-apply" && strings.HasPrefix(p, shimDir+string(filepath.Separator))) {
				return err
			}
			rel, err := filepath.Rel(root.dir, p)
			if err != nil {
				return err
			}
			if _, ok := tree[root.prefix+filepath.ToSlash(rel)]; !ok {
				t.Errorf("%s: produced %s%s, not in the golden tree", step, root.prefix, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// settingsChecker compares every key but "hooks" with the golden and checks that hooks holds
// the exec-form agi entry.
func settingsChecker(t *testing.T, wantCommand string) func(want, got string) {
	return func(want, got string) {
		t.Helper()
		w, g := parse(t, want), parse(t, got)
		for _, m := range w.Members {
			if m.Key == "hooks" {
				continue
			}
			gv, ok := g.Get(m.Key)
			if !ok || !jsonc.DeepEqual(m.Value, gv) {
				t.Errorf("settings key %q = %s, golden %s", m.Key, jsonc.Marshal(gv), jsonc.Marshal(m.Value))
			}
		}
		for _, m := range g.Members {
			if _, ok := w.Get(m.Key); !ok && m.Key != "hooks" {
				t.Errorf("settings has extra key %q", m.Key)
			}
		}
		groups := get(t, g, "hooks", "PreToolUse")
		if len(groups.Items) != 1 || get(t, groups.Items[0], "matcher").Str != "Bash" {
			t.Fatalf("PreToolUse = %s", jsonc.Marshal(groups))
		}
		entries := get(t, groups.Items[0], "hooks")
		if len(entries.Items) != 1 {
			t.Fatalf("hooks = %s", jsonc.Marshal(entries))
		}
		wantEntry := `{"type":"command","command":` + strconv.Quote(wantCommand) + `,"args":["hook","commit-guard"],"onFailure":"block"}`
		if got := jsonc.Marshal(entries.Items[0]); got != wantEntry {
			t.Errorf("hook entry = %s, want %s", got, wantEntry)
		}
	}
}

func TestGoldenParity(t *testing.T) {
	for _, scope := range []string{"user", "project"} {
		for _, rt := range tiers.Runtimes {
			scenario := "commit-" + scope + "-" + string(rt)
			t.Run(scenario, func(t *testing.T) {
				home, project := t.TempDir(), t.TempDir()
				raw, err := os.ReadFile(filepath.Join(goldenBase, scenario, "01-apply", "config.json"))
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := config.Parse([]byte(strings.ReplaceAll(string(raw), "<PROJECT>", jsonPath(project))), catalog.ConfigOptions())
				if err != nil {
					t.Fatal(err)
				}
				p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
				a := app.New(p)
				a.Cwd = project
				plan, err := a.BuildPlan(cfg, nil)
				if err != nil {
					t.Fatal(err)
				}
				if res, err := a.Apply(cfg, plan); err != nil || len(res.Errors) != 0 {
					t.Fatalf("apply: %v %v", err, res.Errors)
				}
				command, settings, entryKey := hookcmd.ShimPath(p), "HOME/.claude/settings.json", key("")
				if scope == "project" {
					command, settings, entryKey = hookcmd.ProjectCommand, "PROJECT/.claude/settings.json", key(project)
				}
				check := settingsChecker(t, command)
				compareTree(t, "01-apply", readTree(t, scenario, "01-apply"), home, project, settings, check)
				if _, err := a.UninstallSelection(app.Selection{Key: entryKey}, false); err != nil {
					t.Fatal(err)
				}
				compareTree(t, "08-uninstall", readTree(t, scenario, "08-uninstall"), home, project, settings, check)
				if _, err := os.Lstat(hookcmd.ShimPath(p)); !os.IsNotExist(err) {
					t.Errorf("shim %s still exists after uninstall: %v", hookcmd.ShimPath(p), err)
				}
			})
		}
	}
}

func TestItemRegistered(t *testing.T) {
	it, ok := catalog.Lookup(commit.ID)
	if !ok || it.Title != "Commit titles" {
		t.Fatalf("lookup = %+v, %v", it, ok)
	}
}
