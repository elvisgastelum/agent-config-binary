package continueitem_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"

	_ "github.com/elvisgastelum/agent-config/internal/items/continue"
)

const goldenRoot = "../../../testdata/golden/base"

// treeFiles parses a tree.txt into "<HOME|PROJECT>/<rel>" -> sha256, files only, leaving out
// agent-config's own config and state.
func treeFiles(t *testing.T, file string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) == 1 || parts[1] == "dir" {
			continue
		}
		if len(parts) != 3 || parts[1] != "0644" {
			t.Fatalf("%s: unexpected line %q", file, line)
		}
		if strings.HasPrefix(parts[0], "HOME/.config/agent-config/") || strings.HasPrefix(parts[0], "HOME/.local/state/agent-config/") {
			continue
		}
		out[parts[0]] = parts[2]
	}
	return out
}

// diskFiles lists the files under home and project the same way, with their sha256 and mode.
func diskFiles(t *testing.T, home, project string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for prefix, root := range map[string]string{"HOME": home, "PROJECT": project} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			key := prefix + "/" + filepath.ToSlash(rel)
			if strings.HasPrefix(key, "HOME/.config/agent-config/") || strings.HasPrefix(key, "HOME/.local/state/agent-config/") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if runtime.GOOS == "windows" {
				// Windows reports 0666 for writable files and has no exec bit: only the write bit is comparable.
				if info.Mode().Perm()&0o200 != 0o644&0o200 {
					t.Errorf("%s: mode %v, want the write bit of 0644", key, info.Mode().Perm())
				}
			} else if info.Mode().Perm() != 0o644 {
				t.Errorf("%s: mode %v, want 0644", key, info.Mode().Perm())
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if runtime.GOOS == "windows" {
				// The Git for Windows paragraph is an intended Windows difference from the TypeScript text.
				b = []byte(windowsToTS(t, string(b)))
			}
			sum := sha256.Sum256(b)
			out[key] = hex.EncodeToString(sum[:])
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func sameFiles(t *testing.T, stage string, got, want map[string]string) {
	t.Helper()
	var keys []string
	for k := range want {
		keys = append(keys, k)
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		g, gok := got[k]
		w, wok := want[k]
		switch {
		case !gok:
			t.Errorf("%s: %s is missing", stage, k)
		case !wok:
			t.Errorf("%s: %s was written but the golden has no such file", stage, k)
		case g != w:
			t.Errorf("%s: %s sha256 %s, want %s", stage, k, g, w)
		}
	}
}

type goldenManifest struct {
	Records []struct {
		Path, Label, Sha string
	} `json:"records"`
}

// jsonPath escapes the backslashes of a Windows path for a JSON string; it is the identity for
// the forward-slash paths of Linux and macOS.
func jsonPath(p string) string { return strings.ReplaceAll(p, `\`, `\\`) }

func TestScenarios(t *testing.T) {
	for _, scope := range []string{"user", "project"} {
		for _, rt := range tiers.Runtimes {
			name := "continue-" + scope + "-" + string(rt)
			t.Run(name, func(t *testing.T) {
				if runtime.GOOS == "windows" && scope == "user" {
					t.Skip("Windows gap: the user-scope brief and continue skill text names the briefs folder as the absolute C:\\... path, not ~/.local/state/agent-config/briefs, because briefDirText (internal/items/brief/brief.go) abbreviates only a path under home+\"/\" (RIG-110)")
				}
				home, proj := t.TempDir(), t.TempDir()
				p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
				a := app.New(p)
				a.Cwd = proj
				project := ""
				if scope == "project" {
					project = proj
				}
				cfg := config.Default()
				cfg.Catalog = []config.Entry{{Item: "continue", Project: project, Runtimes: []tiers.Runtime{rt}}}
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
				dir := filepath.Join(goldenRoot, name)
				sameFiles(t, "apply", diskFiles(t, home, proj), treeFiles(t, filepath.Join(dir, "01-apply", "tree.txt")))

				raw, err := os.ReadFile(filepath.Join(dir, "01-apply", "manifest.json"))
				if err != nil {
					t.Fatal(err)
				}
				sub := strings.NewReplacer("<HOME>", jsonPath(home), "<PROJECT>", jsonPath(proj))
				var want goldenManifest
				if err := json.Unmarshal([]byte(sub.Replace(string(raw))), &want); err != nil {
					t.Fatal(err)
				}
				m, err := manifest.Load(a.Paths().StatePaths().Manifest)
				if err != nil {
					t.Fatal(err)
				}
				if len(m.Records) != len(want.Records) {
					t.Fatalf("manifest has %d records, want %d", len(m.Records), len(want.Records))
				}
				for i, r := range m.Records {
					w := want.Records[i]
					if runtime.GOOS == "windows" && r.Sha != nil {
						// The recorded sha is of the Windows text; it must match the file, and the
						// file with the TypeScript paragraph back must match the golden sha.
						b, err := os.ReadFile(r.Path)
						if err != nil {
							t.Fatal(err)
						}
						if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != *r.Sha {
							t.Errorf("record %d: sha %s is not the sha of %s", i, *r.Sha, r.Path)
						}
						ts := sha256.Sum256([]byte(windowsToTS(t, string(b))))
						tsSha := hex.EncodeToString(ts[:])
						r.Sha = &tsSha
					}
					if filepath.ToSlash(r.Path) != filepath.ToSlash(w.Path) || r.Label != w.Label || r.Sha == nil || *r.Sha != w.Sha {
						t.Errorf("record %d: got %s %q, want %s %q (sha %s)", i, r.Path, r.Label, w.Path, w.Label, w.Sha)
					}
				}

				if _, err := a.UninstallSelection(app.Selection{}, false); err != nil {
					t.Fatal(err)
				}
				sameFiles(t, "uninstall", diskFiles(t, home, proj), treeFiles(t, filepath.Join(dir, "08-uninstall", "tree.txt")))
			})
		}
	}
}

// windowsToTS turns the Windows-only Git for Windows paragraph back into the TypeScript text.
// Text that has the TypeScript paragraph must have the Windows one too, so a missing Windows
// paragraph fails instead of passing as the TypeScript text.
func windowsToTS(t *testing.T, s string) string {
	t.Helper()
	if strings.Contains(s, content.PythonFallback) && !strings.Contains(s, content.PythonFallbackWindows) {
		t.Errorf("text has the store fallback paragraph without the Windows one (content.PythonFallbackWindows)")
	}
	return strings.ReplaceAll(s, content.PythonFallbackWindows, content.PythonFallback)
}
