package statusline_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const goldenBase = "../../../testdata/golden/base"

type env struct {
	a    *app.App
	home string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	a := app.New(p)
	a.Engine.Version = "9.9.9"
	a.Cwd = t.TempDir()
	return &env{a: a, home: home}
}

func cfgFor(item string, rts ...tiers.Runtime) config.Config {
	c := config.Default()
	c.Catalog = []config.Entry{{Item: item, Runtimes: rts}}
	return c
}

func plan(t *testing.T, e *env, cfg config.Config) app.Plan {
	t.Helper()
	p, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func install(t *testing.T, e *env, cfg config.Config) {
	t.Helper()
	p := plan(t, e, cfg)
	res, err := e.a.Apply(cfg, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
}

func uninstall(t *testing.T, e *env, key string) {
	t.Helper()
	out, err := e.a.UninstallSelection(app.Selection{Key: key}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Kept()) != 0 || len(out.RestoreErrors) != 0 {
		t.Fatalf("uninstall outcome = %+v", out)
	}
}

func requireUnchanged(t *testing.T, p app.Plan) {
	t.Helper()
	if len(p.Ops) == 0 {
		t.Fatal("empty plan")
	}
	for _, o := range p.Ops {
		if o.Action != ops.ActionUnchanged {
			t.Errorf("%s: action = %s, want unchanged", o.Op.Label, o.Action)
		}
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// goldenEntry is one line of a golden tree.txt: a file with its mode and sha, or a directory.
type goldenEntry struct {
	rel, mode, sha string
	dir            bool
}

// cliOwned are the files the CLI and app write, not the item.
var cliOwned = map[string]bool{
	".config/agent-config/config.json":        true,
	".local/state/agent-config/manifest.json": true,
}

func goldenTree(t *testing.T, scenario, step string) []goldenEntry {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenBase, scenario, step, "tree.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var out []goldenEntry
	for _, line := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		f := strings.Split(line, "\t")
		rel := strings.TrimSuffix(strings.TrimPrefix(f[0], "HOME/"), "/")
		switch {
		case len(f) == 2 && f[1] == "dir":
			out = append(out, goldenEntry{rel: rel, dir: true})
		case len(f) == 3:
			out = append(out, goldenEntry{rel: rel, mode: f[1], sha: f[2]})
		default:
			t.Fatalf("bad tree line %q", line)
		}
	}
	return out
}

// blob reads a golden blob with the <HOME> token replaced by home.
func blob(t *testing.T, sha, home string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenBase, "_blobs", sha))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "<HOME>", home)
}

// homeFiles lists the files under home (slash-separated, relative) with their modes, minus
// the CLI-owned ones and any in skip.
func homeFiles(t *testing.T, home string, skip ...string) map[string]fs.FileMode {
	t.Helper()
	out := map[string]fs.FileMode{}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(home, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if cliOwned[rel] {
			return nil
		}
		for _, s := range skip {
			if rel == s {
				return nil
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[rel] = info.Mode().Perm()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// checkTree compares the files under home with the golden tree of a scenario step: the same
// files, bytes and modes. rewrite may change a golden blob's text before the comparison, and
// skip names files the item's Go port adds that the TypeScript run did not.
func checkTree(t *testing.T, e *env, scenario, step string, rewrite func(rel, text string) string, skip ...string) {
	t.Helper()
	got := homeFiles(t, e.home, skip...)
	want := map[string]bool{}
	for _, g := range goldenTree(t, scenario, step) {
		if g.dir || cliOwned[g.rel] || g.rel == "" || slices.Contains(skip, g.rel) {
			continue
		}
		want[g.rel] = true
		mode, ok := got[g.rel]
		if !ok {
			t.Errorf("%s %s: %s missing", scenario, step, g.rel)
			continue
		}
		text := blob(t, g.sha, e.home)
		if rewrite != nil {
			text = rewrite(g.rel, text)
		}
		if read(t, filepath.Join(e.home, filepath.FromSlash(g.rel))) != text {
			t.Errorf("%s %s: %s differs from the golden blob", scenario, step, g.rel)
		}
		if runtime.GOOS != "windows" && mode.String() != goldenMode(t, g.mode) {
			t.Errorf("%s %s: %s mode = %s, want %s", scenario, step, g.rel, mode, g.mode)
		}
	}
	var extra []string
	for rel := range got {
		if !want[rel] {
			extra = append(extra, rel)
		}
	}
	sort.Strings(extra)
	if len(extra) != 0 {
		t.Errorf("%s %s: unexpected files %v", scenario, step, extra)
	}
}

// goldenMode turns a golden octal mode such as 0644 into fs.FileMode's string form.
func goldenMode(t *testing.T, octal string) string {
	t.Helper()
	var m uint32
	for _, c := range octal {
		if c < '0' || c > '7' {
			t.Fatalf("bad mode %q", octal)
		}
		m = m<<3 | uint32(c-'0')
	}
	return fs.FileMode(m).String()
}
