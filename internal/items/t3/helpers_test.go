package t3_test

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/items/planning"
	"github.com/elvisgastelum/agent-config/internal/paths"

	// The items the composer targets register themselves; planning does not, see TestMain.
	_ "github.com/elvisgastelum/agent-config/internal/items/brief"
	_ "github.com/elvisgastelum/agent-config/internal/items/continue"
	_ "github.com/elvisgastelum/agent-config/internal/items/kaneo"
)

const (
	goldenBase   = "../../../testdata/golden/base"
	goldenSeeded = "../../../testdata/golden/seeded"
)

// The planning item is not registered by its package: the catalog wiring does that, so the tests do.
func TestMain(m *testing.M) {
	hookcmd.AssumeImplemented()
	catalog.Register(planning.Item())
	os.Exit(m.Run())
}

type env struct {
	a    *app.App
	home string
	proj string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	a := app.New(p)
	a.Engine.Version = "9.9.9"
	n := 0
	a.Engine.Now = func() time.Time {
		n++
		return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(n) * time.Second)
	}
	a.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	e := &env{a: a, home: home, proj: t.TempDir()}
	a.Cwd = e.proj
	return e
}

func cfgWith(entries ...config.Entry) config.Config {
	c := config.Default()
	c.Catalog = entries
	return c
}

// install plans only keys (every entry when nil), applies the plan and fails on any error.
func install(t *testing.T, e *env, cfg config.Config, keys []string) app.Plan {
	t.Helper()
	plan, err := e.a.BuildPlan(cfg, keys)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
	return plan
}

// uninstall removes the entry the way `agi uninstall <item> [--project]` does and fails when a
// file is kept.
func uninstall(t *testing.T, e *env, key string) {
	t.Helper()
	out, err := e.a.UninstallSelection(app.Selection{Key: key}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RestoreErrors) != 0 || len(out.Kept()) != 0 {
		t.Errorf("uninstall %s: %+v", key, out)
	}
}

// treeEntry is one line of a tree.txt without its path: "dir", "symlink\t<target>" or "<mode>\t<sha256>".
type treeEntry struct {
	line string
	// file is the file's path on disk, "" for a directory or a symlink.
	file string
}

type tree map[string]treeEntry

// parseTree reads a recorded tree.txt; the entries have no files on disk.
func parseTree(t *testing.T, file string) tree {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	out := tree{}
	for _, l := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if l == "" {
			continue
		}
		key, rest, ok := strings.Cut(l, "\t")
		if !ok {
			t.Fatalf("%s: bad line %q", file, l)
		}
		out[key] = treeEntry{line: rest}
	}
	return out
}

// walkTree lists root in the tree.txt format under prefix ("HOME" or "PROJECT") and adds the
// result to out. The content of each file is not hashed: tests compare it with the blob.
func walkTree(t *testing.T, out tree, prefix, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		key := prefix + "/" + filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			out[key] = treeEntry{line: "symlink\t" + target}
		case d.IsDir():
			out[key+"/"] = treeEntry{line: "dir"}
		default:
			out[key] = treeEntry{line: fmt.Sprintf("%04o", info.Mode().Perm()), file: p}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (tr tree) keys() []string {
	keys := make([]string, 0, len(tr))
	for k := range tr {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (e *env) goTree(t *testing.T) tree {
	t.Helper()
	tr := tree{}
	walkTree(t, tr, "HOME", e.home)
	walkTree(t, tr, "PROJECT", e.proj)
	return tr
}

// blob is a recorded file's content with the sandbox paths still normalised.
func blob(t *testing.T, root, sha string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, "_blobs", sha))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func normalise(e *env, text string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, e.proj, "<PROJECT>"), e.home, "<HOME>")
	if runtime.GOOS == "windows" {
		// The Git for Windows paragraph is an intended Windows difference from the TypeScript text.
		text = strings.ReplaceAll(text, content.PythonFallbackWindows, content.PythonFallback)
	}
	return text
}

// ignored is state the app may or may not write; no scenario compares it.
func ignored(key string) bool {
	for _, p := range []string{"HOME/.config/", "HOME/.local/", "HOME/.local/state/"} {
		if key == p {
			return true
		}
	}
	for _, p := range []string{"HOME/.config/agent-config/", "HOME/.local/state/agent-config/"} {
		if strings.HasPrefix(key, p) {
			return true
		}
	}
	return false
}

// shimKeys is the user-scope hook shim and its directories, which only the Go app writes.
func shimKeys(e *env) []string {
	rel := strings.TrimPrefix(hookcmd.ShimPath(e.a.Paths()), e.home)
	parts := strings.Split(strings.Trim(rel, "/"), "/")
	var keys []string
	for i := range parts {
		k := "HOME/" + strings.Join(parts[:i+1], "/")
		if i < len(parts)-1 {
			k += "/"
		}
		keys = append(keys, k)
	}
	return keys
}

// compareTree reports every difference between the Go tree and the recorded one as an error
// keyed <scenario>/<step>/<tree key>. The keys in skip are taken out of both trees, to be
// asserted by the caller.
func compareTree(t *testing.T, e *env, root, name, step string, want, got tree, skip map[string]bool) {
	t.Helper()
	label := func(k string) string { return name + "/" + step + "/" + k }
	for _, k := range want.keys() {
		if ignored(k) || skip[k] {
			continue
		}
		w := want[k]
		g, ok := got[k]
		if !ok {
			t.Errorf("missing: %s", label(k))
			continue
		}
		mode, sha, isFile := strings.Cut(w.line, "\t")
		if !isFile || strings.HasPrefix(w.line, "symlink") {
			if g.line != w.line {
				t.Errorf("differs: %s: want %q, got %q", label(k), w.line, g.line)
			}
			continue
		}
		if g.line != mode && runtime.GOOS != "windows" { // Windows reports 0666 for writable files; contents are compared below
			t.Errorf("mode differs: %s: want %s, got %s", label(k), mode, g.line)
		}
		b, err := os.ReadFile(g.file)
		if err != nil {
			t.Fatal(err)
		}
		if diff := golden.UnifiedDiff("golden", "go", blob(t, root, sha), normalise(e, string(b))); diff != "" {
			t.Errorf("content differs: %s\n%s", label(k), diff)
		}
	}
	for _, k := range got.keys() {
		if _, ok := want[k]; !ok && !ignored(k) && !skip[k] {
			t.Errorf("extra: %s", label(k))
		}
	}
}

func readJSON(t *testing.T, file string, into any) {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
}
