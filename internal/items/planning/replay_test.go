package planning_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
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
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// The item is not registered by its package: the catalog wiring does that, so the tests do.
func TestMain(m *testing.M) {
	hookcmd.AssumeImplemented()
	catalog.Register(planning.Item())
	os.Exit(m.Run())
}

// sandbox is a HOME and a project under one root, driven through internal/app.
type sandbox struct {
	root, home, project string
	app                 *app.App
	norm                *golden.Normalizer
}

func newSandbox(t *testing.T) *sandbox {
	t.Helper()
	root := t.TempDir()
	s := &sandbox{root: root, home: filepath.Join(root, "home"), project: filepath.Join(root, "project")}
	for _, d := range []string{s.home, s.project} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	home := s.home
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	s.app = app.New(p)
	s.app.Engine.Version = "9.9.9"
	n := 0
	s.app.Engine.Now = func() time.Time {
		n++
		return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(n) * time.Second)
	}
	s.app.LookPath = func(string) (string, error) { return "", os.ErrNotExist }
	s.app.Cwd = s.project
	s.norm = golden.NewNormalizer(root, "", "", "", "")
	return s
}

func (s *sandbox) config(e config.Entry) config.Config {
	c := config.Default()
	c.Catalog = []config.Entry{e}
	return c
}

// plan builds the plan for the one entry.
func (s *sandbox) plan(t *testing.T, cfg config.Config) app.Plan {
	t.Helper()
	e := cfg.Catalog[0]
	plan, err := s.app.BuildPlan(cfg, []string{catalog.EntryKey(e.Item, e.Project)})
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// install plans and applies the entry and fails on any error.
func (s *sandbox) install(t *testing.T, cfg config.Config) app.Plan {
	t.Helper()
	plan := s.plan(t, cfg)
	res, err := s.app.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
	return plan
}

func (s *sandbox) uninstall(t *testing.T, key string) {
	t.Helper()
	out, err := s.app.UninstallSelection(app.Selection{Key: key}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Kept()) != 0 || len(out.RestoreErrors) != 0 {
		t.Fatalf("uninstall kept %v, restore errors %v", out.Kept(), out.RestoreErrors)
	}
}

type goldenFile struct {
	mode fs.FileMode
	sha  string
}

type goldenTree struct {
	files map[string]goldenFile
	dirs  map[string]bool
}

// parseTree reads a recorded tree.txt: "path<TAB>dir" or "path<TAB>mode<TAB>sha256".
func parseTree(t *testing.T, path string) goldenTree {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tree := goldenTree{files: map[string]goldenFile{}, dirs: map[string]bool{}}
	for _, line := range strings.Split(strings.TrimRight(string(raw), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		switch {
		case len(f) == 2 && f[1] == "dir":
			tree.dirs[strings.TrimSuffix(f[0], "/")] = true
		case len(f) == 3:
			mode, err := strconv.ParseUint(f[1], 8, 32)
			if err != nil {
				t.Fatalf("%s: mode in %q: %v", path, line, err)
			}
			tree.files[f[0]] = goldenFile{fs.FileMode(mode), f[2]}
		default:
			t.Fatalf("%s: cannot read tree line %q", path, line)
		}
	}
	return tree
}

// producedTree lists what is under HOME and PROJECT as the recorded trees name it.
func (s *sandbox) producedTree(t *testing.T) (files map[string]fs.FileMode, dirs map[string]bool) {
	t.Helper()
	files, dirs = map[string]fs.FileMode{}, map[string]bool{}
	for token, root := range map[string]string{"HOME": s.home, "PROJECT": s.project} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil || rel == "." {
				return err
			}
			key := token + "/" + filepath.ToSlash(rel)
			if d.IsDir() {
				dirs[key] = true
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			files[key] = info.Mode()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files, dirs
}

const (
	configFile   = "HOME/.config/agent-config/config.json"
	manifestFile = "HOME/.local/state/agent-config/manifest.json"
	sharedDir    = "HOME/.local/share/"
)

// compareTree checks the sandbox against a recorded tree, with the exec-form hook differences
// of testdata/differences/hooks.yaml for Claude: no hooks directory (the guard runs inside agi),
// the shim under HOME/.local/share at user scope, and settings.json holding one exec-form
// entry (checked by checkSettings) instead of the recorded node command.
func (s *sandbox) compareTree(t *testing.T, base, step string, rts []tiers.Runtime, project bool, afterUninstall bool) {
	t.Helper()
	g := parseTree(t, filepath.Join(base, step, "tree.txt"))
	claude := slices.Contains(rts, tiers.Claude)
	settingsKey := "HOME/.claude/settings.json"
	if project {
		settingsKey = "PROJECT/.claude/settings.json"
	}
	hooksDirs := []string{"HOME/.claude/hooks", "PROJECT/.claude/hooks"}
	underHooks := func(key string) bool {
		return slices.ContainsFunc(hooksDirs, func(d string) bool { return key == d || strings.HasPrefix(key, d+"/") })
	}
	files, dirs := s.producedTree(t)

	for key := range files {
		if underHooks(key) {
			t.Errorf("%s: %s exists, but the guard runs inside agi", step, key)
		}
	}
	for key, want := range g.files {
		if key == configFile || key == manifestFile || (claude && underHooks(key)) {
			continue
		}
		mode, ok := files[key]
		if !ok {
			t.Errorf("%s: %s is missing", step, key)
			continue
		}
		if key == settingsKey && claude {
			continue
		}
		if mode.Perm() != want.mode && runtime.GOOS != "windows" { // Windows reports 0666 for writable files; contents are compared below
			t.Errorf("%s: %s has mode %04o, want %04o", step, key, mode.Perm(), want.mode)
		}
		got, err := os.ReadFile(filepath.Join(s.rootOf(key), strings.SplitN(key, "/", 2)[1]))
		if err != nil {
			t.Fatal(err)
		}
		blob, err := os.ReadFile(filepath.Join(base, "..", "_blobs", want.sha))
		if err != nil {
			t.Fatal(err)
		}
		text := s.norm.Text(string(got))
		if runtime.GOOS == "windows" {
			// The Git for Windows paragraph is an intended Windows difference from the TypeScript text.
			text = strings.ReplaceAll(text, content.PythonFallbackWindows, content.PythonFallback)
		}
		if text != string(blob) {
			t.Errorf("%s: %s differs from blob %s:\n%s", step, key, want.sha[:12], firstDiff(text, string(blob)))
		}
	}
	for key := range files {
		if key == configFile || key == manifestFile || underHooks(key) {
			continue
		}
		if _, ok := g.files[key]; ok {
			continue
		}
		switch {
		case key == settingsKey && claude && !afterUninstall:
			s.checkSettings(t, step, key, project)
		case claude && !project && !afterUninstall && strings.HasPrefix(key, sharedDir):
			// The fixed hook shim.
		default:
			t.Errorf("%s: extra file %s", step, key)
		}
	}
	if _, ok := g.files[settingsKey]; ok && claude && !afterUninstall {
		s.checkSettings(t, step, settingsKey, project)
	}
	for key := range g.dirs {
		if underHooks(key) {
			continue
		}
		if !dirs[key] {
			t.Errorf("%s: directory %s is missing", step, key)
		}
	}
	for key := range dirs {
		if g.dirs[key] || underHooks(key) || (claude && !project && strings.HasPrefix(key+"/", sharedDir)) {
			continue
		}
		t.Errorf("%s: extra directory %s", step, key)
	}
}

func (s *sandbox) rootOf(key string) string {
	if strings.HasPrefix(key, "HOME/") {
		return s.home
	}
	return s.project
}

// checkSettings asserts settings.json holds exactly the one exec-form guard entry.
func (s *sandbox) checkSettings(t *testing.T, step, key string, project bool) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.rootOf(key), strings.SplitN(key, "/", 2)[1]))
	if err != nil {
		t.Fatal(err)
	}
	command := hookcmd.ShimPath(s.app.Paths())
	if project {
		command = hookcmd.ProjectCommand
	}
	want := map[string]any{"hooks": map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": planning.PlanningGuardMatcher,
		"hooks": []any{map[string]any{
			"type": "command", "command": command,
			"args": []any{"hook", planning.PlanningGuardName}, "onFailure": "block",
		}},
	}}}}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %s: %v", step, key, err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: %s = %s\nwant %v", step, key, raw, want)
	}
}

func firstDiff(got, want string) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	ctx := func(s string) string { return s[max(i-30, 0):min(i+30, len(s))] }
	return "first difference at byte " + strconv.Itoa(i) + ":\n  golden: " + strconv.Quote(ctx(want)) + "\n  go:     " + strconv.Quote(ctx(got))
}

func TestReplayRecordedScenarios(t *testing.T) {
	base := filepath.Join("..", "..", "..", "testdata", "golden", "base")
	dirs, err := filepath.Glob(filepath.Join(base, "planning-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 8 {
		t.Fatalf("found %d planning scenarios, want 8", len(dirs))
	}
	for _, dir := range dirs {
		raw, err := os.ReadFile(filepath.Join(dir, "scenario.json"))
		if err != nil {
			t.Fatal(err)
		}
		var sc struct {
			Name     string
			Scope    string
			Runtimes []tiers.Runtime
		}
		if err := json.Unmarshal(raw, &sc); err != nil {
			t.Fatal(err)
		}
		t.Run(sc.Name, func(t *testing.T) {
			s := newSandbox(t)
			entry := config.Entry{Item: planning.Planning, Runtimes: sc.Runtimes}
			project := sc.Scope == "project"
			if project {
				entry.Project = s.project
			}
			cfg := s.config(entry)

			s.install(t, cfg)
			s.compareTree(t, dir, "01-apply", sc.Runtimes, project, false)

			again := s.plan(t, cfg)
			for _, p := range again.Ops {
				if p.Action != ops.ActionUnchanged && p.Action != ops.ActionSkip {
					t.Errorf("re-apply plans %s for %s", p.Action, p.Op.Path)
				}
			}
			if _, err := s.app.Apply(cfg, again); err != nil {
				t.Fatal(err)
			}
			s.compareTree(t, dir, "02-reapply", sc.Runtimes, project, false)

			s.uninstall(t, catalog.EntryKey(planning.Planning, entry.Project))
			s.compareTree(t, dir, "08-uninstall", sc.Runtimes, project, true)
		})
	}
}
