package kaneo_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/items/kaneo"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

const goldenBase = "../../../testdata/golden/base"

var goldenScenarios = []struct {
	name    string
	project bool
}{
	{"kaneo-user-claude", false},
	{"kaneo-user-codex", false},
	{"kaneo-user-opencode", false},
	{"kaneo-user-pi", false},
	{"kaneo-user-claude-no-url", false},
	{"kaneo-project-claude", true},
	{"kaneo-project-codex", true},
	{"kaneo-project-opencode", true},
	{"kaneo-project-pi", true},
}

type treeFile struct{ mode, sha string }

// readTree parses a golden tree.txt into its file lines, keyed by path.
func readTree(t *testing.T, file string) map[string]treeFile {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]treeFile{}
	for _, line := range strings.Split(string(raw), "\n") {
		f := strings.Split(line, "\t")
		if len(f) == 3 {
			files[f[0]] = treeFile{f[1], f[2]}
		}
	}
	return files
}

// isState says whether a tree path is one the run itself writes: the saved config and the
// manifest, which the test does not compare.
func isState(rel string) bool {
	return rel == "HOME/.config/agent-config/config.json" || rel == "HOME/.local/state/agent-config/manifest.json"
}

// checkTree compares every file under home and project with the golden tree: each tree file
// byte for byte and by mode, and no produced file outside it.
func checkTree(t *testing.T, step, treeFile_ string, home, project string) {
	t.Helper()
	want := readTree(t, treeFile_)
	swap := strings.NewReplacer("<HOME>", home, "<PROJECT>", project)
	jswap := strings.NewReplacer("<HOME>", jsonPath(home), "<PROJECT>", jsonPath(project))
	for rel, f := range want {
		if isState(rel) {
			continue
		}
		path := filepath.Join(home, strings.TrimPrefix(rel, "HOME/"))
		if strings.HasPrefix(rel, "PROJECT/") {
			path = filepath.Join(project, strings.TrimPrefix(rel, "PROJECT/"))
		}
		blob, err := os.ReadFile(filepath.Join(goldenBase, "_blobs", f.sha))
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("%s: %s: %v", step, rel, err)
			continue
		}
		sw := swap
		if strings.HasSuffix(rel, ".json") {
			sw = jswap
		}
		if string(got) != sw.Replace(string(blob)) {
			t.Errorf("%s: %s differs from the golden: %s", step, rel, firstDiff(string(got), sw.Replace(string(blob))))
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS == "windows" {
			continue // Windows reports 0666 for writable files; contents are compared above
		}
		if mode := fmt.Sprintf("%04o", info.Mode().Perm()); mode != f.mode {
			t.Errorf("%s: %s has mode %s, want %s", step, rel, mode, f.mode)
		}
	}
	for _, root := range []struct{ dir, prefix string }{{home, "HOME/"}, {project, "PROJECT/"}} {
		if root.dir == "" {
			continue
		}
		err := filepath.WalkDir(root.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root.dir, p)
			if err != nil {
				return err
			}
			rel = root.prefix + filepath.ToSlash(rel)
			if _, ok := want[rel]; !ok && !isState(rel) {
				t.Errorf("%s: produced %s, which is not in the golden tree", step, rel)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// jsonPath escapes the backslashes of a Windows path for a JSON string; it is the identity for
// the forward-slash paths of Linux and macOS.
func jsonPath(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }

func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	ctx := func(s string) string { return s[max(i-30, 0):min(i+30, len(s))] }
	return fmt.Sprintf("first difference at byte %d (got %d bytes, want %d):\n  golden: %q\n  go:     %q", i, len(got), len(want), ctx(want), ctx(got))
}

func TestGolden(t *testing.T) {
	for _, sc := range goldenScenarios {
		t.Run(sc.name, func(t *testing.T) {
			dir := filepath.Join(goldenBase, sc.name)
			home := t.TempDir()
			project := ""
			if sc.project {
				project = t.TempDir()
			}
			raw, err := os.ReadFile(filepath.Join(dir, "01-apply", "config.json"))
			if errors.Is(err, fs.ErrNotExist) {
				// The CLI refused the install (kaneo needs --url), so nothing was written;
				// TestNoURLPlansNoMCPOp covers the item without a url.
				for rel := range readTree(t, filepath.Join(dir, "01-apply", "tree.txt")) {
					if !isState(rel) {
						t.Errorf("refused install left %s", rel)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			raw = []byte(strings.ReplaceAll(string(raw), "<PROJECT>", jsonPath(project)))
			cfg, err := config.Parse(raw, catalog.ConfigOptions())
			if err != nil {
				t.Fatal(err)
			}
			p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
			a := app.New(p)
			plan, err := a.BuildPlan(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := a.Apply(cfg, plan)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Errors) != 0 {
				t.Fatalf("apply errors: %v", res.Errors)
			}
			checkTree(t, "apply", filepath.Join(dir, "01-apply", "tree.txt"), home, project)

			if _, err := a.UninstallSelection(app.Selection{Key: catalog.EntryKey("kaneo", project)}, false); err != nil {
				t.Fatal(err)
			}
			checkTree(t, "uninstall", filepath.Join(dir, "08-uninstall", "tree.txt"), home, project)
		})
	}
}

func TestPlainHTTPURLWarning(t *testing.T) {
	setting := kaneo.Item().Settings[0]
	const want = "http://k.example.com is not https: Kaneo MCP traffic, including any credentials, is sent unencrypted"
	if got := setting.Warning("http://k.example.com"); got != want {
		t.Errorf("warning = %q, want %q", got, want)
	}
}
