package migrate

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

type scenario struct {
	Name  string            `json:"name"`
	Runs  int               `json:"runs"`
	Files map[string]string `json:"files"`
	Dirs  []string          `json:"dirs"`
}

type expectedRun struct {
	Moved    []string `json:"moved"`
	Warnings []string `json:"warnings"`
}

type expected struct {
	Results   []expectedRun     `json:"results"`
	Files     map[string]string `json:"files"`
	EmptyDirs []string          `json:"emptyDirs"`
}

var (
	moveWarning   = regexp.MustCompile(`^(could not (?:move|merge) \S+): .*$`)
	manifestError = regexp.MustCompile(`^(moved \S+, but could not update the backup paths in its manifest) \(.*\); they are resolved when used$`)
)

// Error details differ between Node and Go, so only the message around them is compared.
func normalize(warnings []string) []string {
	out := make([]string, 0, len(warnings))
	for _, w := range warnings {
		w = moveWarning.ReplaceAllString(w, "$1: <error>")
		w = manifestError.ReplaceAllString(w, "$1 (<error>); they are resolved when used")
		out = append(out, w)
	}
	return out
}

func normalizeAll(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// homePath matches {{HOME}} and the /seg/seg path after it.
var homePath = regexp.MustCompile(`\{\{HOME\}\}((?:/[^/"\\\s,:;]+)*)`)

// expandHome replaces {{HOME}} in fixture text with home. On Windows the /seg/seg path after it
// becomes a native path (backslash-joined, JSON-escaped in a .json file), so a seeded or expected
// manifest holds the paths a real Windows manifest does. Off Windows it is a plain replacement.
func expandHome(rel, text, home string) string {
	if runtime.GOOS != "windows" {
		return strings.ReplaceAll(text, "{{HOME}}", home)
	}
	sep := `\`
	if strings.HasSuffix(rel, ".json") {
		sep = `\\`
		home = strings.ReplaceAll(home, `\`, `\\`)
	}
	return homePath.ReplaceAllStringFunc(text, func(m string) string {
		return home + strings.ReplaceAll(strings.TrimPrefix(m, "{{HOME}}"), "/", sep)
	})
}

func readJSON(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func build(t *testing.T, home string, sc scenario) {
	t.Helper()
	for rel, content := range sc.Files {
		p := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(expandHome(rel, content, home)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range sc.Dirs {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func homePaths(home string) paths.Paths {
	return paths.New(map[string]string{"HOME": home}, paths.Posix(), nil)
}

// snapshot lists every file (relative path to content) and every empty directory under home.
func snapshot(t *testing.T, home string) (map[string]string, []string) {
	t.Helper()
	files := map[string]string{}
	empty := []string{}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(home, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			entries, err := os.ReadDir(p)
			if err != nil {
				return err
			}
			if len(entries) == 0 && p != home {
				empty = append(empty, rel)
			}
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[rel] = string(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(empty)
	return files, empty
}

func TestMatchesTypeScript(t *testing.T) {
	var scenarios []scenario
	var want map[string]expected
	readJSON(t, "scenarios.json", &scenarios)
	readJSON(t, "expected.json", &want)
	for _, sc := range scenarios {
		exp, ok := want[sc.Name]
		if !ok {
			t.Fatalf("no expected output for %s", sc.Name)
		}
		t.Run(sc.Name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			subPlain := func(s string) string { return expandHome("", s, home) }
			build(t, home, sc)
			p := homePaths(home)
			for i := 0; i < sc.Runs; i++ {
				got := LegacyLayout(p)
				w := exp.Results[i]
				wantMoved := make([]string, 0, len(w.Moved))
				for _, m := range w.Moved {
					wantMoved = append(wantMoved, subPlain(m))
				}
				wantWarn := make([]string, 0, len(w.Warnings))
				for _, m := range w.Warnings {
					wantWarn = append(wantWarn, subPlain(m))
				}
				if !reflect.DeepEqual(normalizeAll(got.Moved), wantMoved) {
					t.Errorf("run %d moved = %v, want %v", i+1, got.Moved, wantMoved)
				}
				if !reflect.DeepEqual(normalize(got.Warnings), normalize(wantWarn)) {
					t.Errorf("run %d warnings = %q, want %q", i+1, got.Warnings, wantWarn)
				}
			}
			files, empty := snapshot(t, home)
			wantFiles := map[string]string{}
			for k, v := range exp.Files {
				wantFiles[k] = expandHome(k, v, home)
			}
			if len(files) != len(wantFiles) {
				t.Errorf("tree has %d files, want %d", len(files), len(wantFiles))
			}
			for k, v := range wantFiles {
				got, ok := files[k]
				if !ok {
					t.Errorf("missing file %s", k)
				} else if got != v {
					t.Errorf("file %s differs:\n got: %s\nwant: %s", k, got, v)
				}
			}
			for k := range files {
				if _, ok := wantFiles[k]; !ok {
					t.Errorf("unexpected file %s", k)
				}
			}
			wantEmpty := exp.EmptyDirs
			if wantEmpty == nil {
				wantEmpty = []string{}
			}
			if !reflect.DeepEqual(empty, wantEmpty) {
				t.Errorf("empty dirs = %v, want %v", empty, wantEmpty)
			}
		})
	}
}

func TestUnwritableStateRootWarns(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	if runtime.GOOS == "windows" {
		t.Skip("os.Chmod(0o500) on a directory does not stop Windows from renaming into it, so the move that must fail succeeds and no warning is produced")
	}
	home := t.TempDir()
	legacy := filepath.Join(home, ".local", "state", "model-ladder")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(legacy, "manifest.json")
	if err := os.WriteFile(manifest, []byte(`{ "version": 1, "records": [] }`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".local", "state")
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })

	res := LegacyLayout(homePaths(home))
	if len(res.Warnings) != 1 || !strings.HasPrefix(res.Warnings[0], "could not move") {
		t.Fatalf("warnings = %q, want one starting with %q", res.Warnings, "could not move")
	}
	if len(res.Moved) != 0 {
		t.Errorf("moved = %v, want none", res.Moved)
	}
	if _, err := os.Stat(manifest); err != nil {
		t.Errorf("legacy manifest should still exist: %v", err)
	}
}
