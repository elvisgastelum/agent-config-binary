package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

var sharedMarkers = manifest.Markers{catalog.BlockMarkers("fake-shared", false)}

// These items register from outside the package; none collides with a real item.
func init() {
	catalog.Register(catalog.Item{
		ID: "fake-skill",
		Ops: func(ctx catalog.Context, entry config.Entry, rt tiers.Runtime) []manifest.Op {
			return []manifest.Op{{
				Kind:      manifest.KindFile,
				Runtime:   rt,
				Component: "catalog",
				Path:      catalog.LayoutFor(ctx.Paths, rt, entry.Project).Skills + "/fake/SKILL.md",
				Label:     "fake skill",
				Content:   catalog.Compose(ctx, "fake-skill", entry.Project, rt, "fake body\n"),
			}}
		},
	})
	catalog.Register(catalog.Item{
		ID:       "fake-shared",
		Runtimes: []tiers.Runtime{tiers.OpenCode, tiers.Codex, tiers.Pi},
		Ops: func(_ catalog.Context, entry config.Entry, rt tiers.Runtime) []manifest.Op {
			if entry.Project == "" {
				return nil
			}
			return []manifest.Op{{
				Kind:      manifest.KindBlock,
				Runtime:   rt,
				Component: "catalog",
				Path:      filepath.Join(entry.Project, "AGENTS.md"),
				Label:     "fake shared",
				Content:   "fake shared block\n",
				Markers:   sharedMarkers,
			}}
		},
	})
	catalog.Register(catalog.Item{
		ID:       "fake-hook",
		Runtimes: []tiers.Runtime{tiers.Claude},
		Ops: func(ctx catalog.Context, entry config.Entry, rt tiers.Runtime) []manifest.Op {
			if entry.Project != "" || rt != tiers.Claude {
				return nil
			}
			return []manifest.Op{hookcmd.Hook{
				Runtime:   tiers.Claude,
				Component: "catalog",
				Settings:  filepath.Join(ctx.Paths.RuntimeDir(tiers.Claude), "settings.json"),
				Event:     "PreToolUse",
				Matcher:   "Read",
				Name:      "fake",
				Scope:     hookcmd.ScopeUser,
			}.Op(ctx.Paths)}
		},
	})
	catalog.RegisterComposer(catalog.Composer{
		Item:    "fake-composer",
		Targets: []string{"fake-skill"},
		Section: func(catalog.Context, config.Entry, string, tiers.Runtime) (string, bool) {
			return "composed line", true
		},
	})
	catalog.Register(catalog.Item{
		ID: "fake-composer",
		Ops: func(catalog.Context, config.Entry, tiers.Runtime) []manifest.Op {
			return nil
		},
	})
	app.RegisterCheck("fake-before-gentle", app.OrderGentleAI-1, func(app.DoctorEnv) ([]app.Check, error) {
		return []app.Check{{Name: "fake-before-gentle", OK: true, Detail: "x"}}, nil
	})
}

type env struct {
	a     *app.App
	home  string
	proj  string
	found map[string]bool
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
	e := &env{a: a, home: home, proj: t.TempDir(), found: map[string]bool{}}
	a.LookPath = func(bin string) (string, error) {
		if e.found[bin] {
			return "/bin/" + bin, nil
		}
		return "", os.ErrNotExist
	}
	a.Cwd = e.proj
	return e
}

func cfgWith(entries ...config.Entry) config.Config {
	c := config.Default()
	c.Catalog = entries
	return c
}

func entry(item, project string, rts ...tiers.Runtime) config.Entry {
	return config.Entry{Item: item, Project: project, Runtimes: rts}
}

func skillPath(e *env, rt tiers.Runtime, project string) string {
	return catalog.LayoutFor(e.a.Paths(), rt, project).Skills + "/fake/SKILL.md"
}

func put(t *testing.T, path, text string) {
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
	_, err := os.Stat(path)
	return err == nil
}

// install plans cfg (limited to only) and applies it.
func install(t *testing.T, e *env, cfg config.Config, only []string) app.ApplyResult {
	t.Helper()
	plan, err := e.a.BuildPlan(cfg, only)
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
	return res
}

func records(t *testing.T, e *env) []*manifest.Record {
	t.Helper()
	m, err := manifest.Load(e.a.Paths().StatePaths().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	return m.Records
}

func str(s string) *string { return &s }

func loadedKeys(t *testing.T, e *env) []string {
	t.Helper()
	cfg, err := e.a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, en := range cfg.Catalog {
		keys = append(keys, catalog.EntryKey(en.Item, en.Project))
	}
	return keys
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the shim is not written on windows")
	}
}

func TestBuildPlanApplyAndReapply(t *testing.T) {
	e := newEnv(t)
	cfg := cfgWith(entry("fake-skill", "", tiers.Claude, tiers.Codex))
	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Ops) != 2 {
		t.Fatalf("plan = %+v", plan.Ops)
	}
	for _, o := range plan.Ops {
		if o.Action != ops.ActionCreate {
			t.Errorf("action = %s", o.Action)
		}
	}
	res, err := e.a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Applied || res.Count(ops.ActionCreate) != 2 {
		t.Fatalf("res = %+v", res)
	}
	for _, rt := range []tiers.Runtime{tiers.Claude, tiers.Codex} {
		if !exists(skillPath(e, rt, "")) {
			t.Errorf("%s skill missing", rt)
		}
	}
	recs := records(t, e)
	if len(recs) != 2 {
		t.Fatalf("records = %d", len(recs))
	}
	for _, r := range recs {
		if r.Item == nil || *r.Item != "fake-skill@user" || r.Version == nil || *r.Version != "9.9.9" {
			t.Errorf("record = %+v", r)
		}
	}

	if err := os.Remove(e.a.Paths().ConfigPath()); err != nil {
		t.Fatal(err)
	}
	plan, err = e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range plan.Ops {
		if o.Action != ops.ActionUnchanged && o.Action != ops.ActionSkip {
			t.Errorf("second plan action = %s", o.Action)
		}
	}
	res, err = e.a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if res.Applied {
		t.Error("second apply reported Applied")
	}
	if !exists(e.a.Paths().ConfigPath()) {
		t.Error("config not saved by a no-change apply")
	}
}

func TestDroppedRuntimePlansRemovals(t *testing.T) {
	e := newEnv(t)
	install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude, tiers.OpenCode)), nil)
	cfg := cfgWith(entry("fake-skill", "", tiers.Claude))
	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Ops) < 2 {
		t.Fatalf("plan = %+v", plan.Ops)
	}
	seenOther := false
	removed := 0
	for _, o := range plan.Ops {
		if o.Action == ops.ActionRemove {
			if seenOther {
				t.Error("a removal comes after a non-removal")
			}
			if o.Op.Runtime != tiers.OpenCode || o.Reason != "no longer part of the configuration" {
				t.Errorf("removal = %+v", o)
			}
			removed++
			continue
		}
		seenOther = true
		if o.Op.Runtime == tiers.OpenCode {
			t.Errorf("opencode op not removed: %+v", o)
		}
	}
	if removed != 1 {
		t.Errorf("removed = %d", removed)
	}
}

func TestMissingProjectWarning(t *testing.T) {
	e := newEnv(t)
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.MkdirAll(gone, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := cfgWith(entry("fake-skill", "", tiers.Claude), entry("fake-skill", gone, tiers.Claude))
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	goneKey := catalog.EntryKey("fake-skill", gone)

	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range plan.Ops {
		if o.Op.Item == goneKey {
			t.Errorf("op for the gone project: %+v", o)
		}
	}
	if len(plan.Warnings) != 1 || !strings.Contains(plan.Warnings[0], "is gone") {
		t.Errorf("warnings = %v", plan.Warnings)
	}
	plan, err = e.a.BuildPlan(cfg, []string{goneKey})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 0 {
		t.Errorf("only=gone warnings = %v", plan.Warnings)
	}
	plan, err = e.a.BuildPlan(cfg, []string{"fake-skill@user"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Warnings) != 0 {
		t.Errorf("only=user warnings = %v", plan.Warnings)
	}
}

// retire renames the item of every record to gone and sets its version when ver is not "".
func retire(t *testing.T, e *env, from, to, ver string) {
	t.Helper()
	file := e.a.Paths().StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range m.Records {
		if r.Item != nil && strings.HasPrefix(*r.Item, from+"@") {
			r.Item = str(to + (*r.Item)[len(from):])
			if ver != "" {
				r.Version = str(ver)
			}
		}
	}
	if err := manifest.Save(file, m); err != nil {
		t.Fatal(err)
	}
}

func removals(plan app.Plan) []ops.Planned {
	var out []ops.Planned
	for _, o := range plan.Ops {
		if o.Action == ops.ActionRemove {
			out = append(out, o)
		}
	}
	return out
}

func TestRetiredItems(t *testing.T) {
	t.Run("removed on a full plan, kept with only", func(t *testing.T) {
		e := newEnv(t)
		install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude)), nil)
		retire(t, e, "fake-skill", "fake-gone", "")
		empty := cfgWith()
		plan, err := e.a.BuildPlan(empty, nil)
		if err != nil {
			t.Fatal(err)
		}
		rm := removals(plan)
		if len(rm) != 1 || rm[0].Op.Item != "fake-gone@user" {
			t.Fatalf("removals = %+v", rm)
		}
		plan, err = e.a.BuildPlan(empty, []string{"fake-skill@user"})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Ops) != 0 {
			t.Errorf("only plan = %+v", plan.Ops)
		}
	})
	t.Run("a newer version is kept", func(t *testing.T) {
		e := newEnv(t)
		install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude)), nil)
		retire(t, e, "fake-skill", "fake-gone", "99.0.0")
		plan, err := e.a.BuildPlan(cfgWith(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Ops) != 0 {
			t.Errorf("plan = %+v", plan.Ops)
		}
	})
	t.Run("a gone project is left alone", func(t *testing.T) {
		e := newEnv(t)
		proj := filepath.Join(t.TempDir(), "proj")
		if err := os.MkdirAll(proj, 0o755); err != nil {
			t.Fatal(err)
		}
		install(t, e, cfgWith(entry("fake-skill", proj, tiers.Claude)), nil)
		retire(t, e, "fake-skill", "fake-gone", "")
		plan, err := e.a.BuildPlan(cfgWith(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(removals(plan)) != 1 {
			t.Fatalf("with the project present: %+v", plan.Ops)
		}
		if err := os.RemoveAll(proj); err != nil {
			t.Fatal(err)
		}
		plan, err = e.a.BuildPlan(cfgWith(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Ops) != 0 {
			t.Errorf("plan = %+v", plan.Ops)
		}
	})
}

func TestUninstallWholeEntry(t *testing.T) {
	e := newEnv(t)
	install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude)), nil)
	skill := skillPath(e, tiers.Claude, "")
	out, err := e.a.UninstallSelection(app.Selection{Key: "fake-skill@user"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Results) != 1 || len(out.Kept()) != 0 {
		t.Errorf("results = %+v", out.Results)
	}
	if exists(skill) {
		t.Error("skill remains")
	}
	if slices.Contains(loadedKeys(t, e), "fake-skill@user") {
		t.Error("entry still saved")
	}
}

func TestUninstallKeepsModified(t *testing.T) {
	e := newEnv(t)
	install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude)), nil)
	skill := skillPath(e, tiers.Claude, "")
	put(t, skill, "edited\n")
	out, err := e.a.UninstallSelection(app.Selection{Key: "fake-skill@user"}, false)
	if err != nil {
		t.Fatal(err)
	}
	kept := out.Kept()
	if len(kept) != 1 || kept[0].Outcome != ops.UndoKeptModified {
		t.Fatalf("kept = %+v", kept)
	}
	if read(t, skill) != "edited\n" {
		t.Error("edited file changed")
	}
	if !slices.Contains(loadedKeys(t, e), "fake-skill@user") {
		t.Error("entry forgotten")
	}
	if _, err := e.a.UninstallSelection(app.Selection{Key: "fake-skill@user"}, true); err != nil {
		t.Fatal(err)
	}
	if exists(skill) {
		t.Error("forced uninstall kept the file")
	}
	if slices.Contains(loadedKeys(t, e), "fake-skill@user") {
		t.Error("forced uninstall kept the entry")
	}
}

func TestPartialUninstallRestoresShared(t *testing.T) {
	e := newEnv(t)
	key := catalog.EntryKey("fake-shared", e.proj)
	install(t, e, cfgWith(entry("fake-shared", e.proj, tiers.OpenCode, tiers.Codex)), nil)
	agents := filepath.Join(e.proj, "AGENTS.md")
	if !strings.Contains(read(t, agents), "fake shared block") {
		t.Fatal("block not installed")
	}
	out, err := e.a.UninstallSelection(app.Selection{Key: key, Runtimes: []tiers.Runtime{tiers.OpenCode}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RestoreErrors) != 0 {
		t.Errorf("restore errors = %v", out.RestoreErrors)
	}
	if !strings.Contains(read(t, agents), "fake shared block") {
		t.Error("block not put back for codex")
	}
	cfg, err := e.a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Catalog) != 1 || !slices.Equal(cfg.Catalog[0].Runtimes, []tiers.Runtime{tiers.Codex}) {
		t.Errorf("catalog = %+v", cfg.Catalog)
	}
}

func TestRestoreSharedDirectoryTarget(t *testing.T) {
	e := newEnv(t)
	key := catalog.EntryKey("fake-shared", e.proj)
	install(t, e, cfgWith(entry("fake-shared", e.proj, tiers.OpenCode, tiers.Codex)), nil)
	agents := filepath.Join(e.proj, "AGENTS.md")
	if _, err := e.a.Engine.Uninstall(func(r *manifest.Record) bool {
		return r.Item != nil && *r.Item == key && r.Runtime == tiers.OpenCode
	}, false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(agents); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(agents, 0o755); err != nil {
		t.Fatal(err)
	}
	errs, err := e.a.RestoreShared(cfgWith(entry("fake-shared", e.proj, tiers.Codex)), []string{agents})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 {
		t.Errorf("errors = %v", errs)
	}
}

func TestComposer(t *testing.T) {
	e := newEnv(t)
	cfg := cfgWith(entry("fake-skill", "", tiers.Claude), entry("fake-composer", "", tiers.Claude))
	install(t, e, cfg, []string{"fake-composer@user"})
	skill := skillPath(e, tiers.Claude, "")
	if !strings.Contains(read(t, skill), "composed line") {
		t.Fatalf("skill = %q", read(t, skill))
	}
	if _, err := e.a.UninstallSelection(app.Selection{Key: "fake-composer@user"}, false); err != nil {
		t.Fatal(err)
	}
	got := read(t, skill)
	if strings.Contains(got, "composed line") || !strings.Contains(got, "fake body") {
		t.Errorf("skill after uninstall = %q", got)
	}
}

func TestShimLifecycle(t *testing.T) {
	skipOnWindows(t)
	e := newEnv(t)
	shim := hookcmd.ShimPath(e.a.Paths())
	cfg := cfgWith(entry("fake-hook", "", tiers.Claude), entry("fake-skill", "", tiers.Claude))
	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	shimAt, hookAt := -1, -1
	for i, o := range plan.Ops {
		switch {
		case o.Op.Path == shim && o.Op.Kind == manifest.KindFile:
			shimAt = i
		case o.Op.Kind == manifest.KindJSONHook:
			hookAt = i
		}
	}
	if shimAt < 0 || hookAt < 0 || shimAt > hookAt {
		t.Fatalf("shim at %d, hook at %d: %+v", shimAt, hookAt, plan.Ops)
	}
	if _, err := e.a.Apply(cfg, plan); err != nil {
		t.Fatal(err)
	}
	if !exists(shim) {
		t.Fatal("shim not written")
	}

	// Another entry goes while the hook stays: the shim stays.
	if _, err := e.a.UninstallSelection(app.Selection{Key: "fake-skill@user"}, false); err != nil {
		t.Fatal(err)
	}
	if !exists(shim) {
		t.Fatal("shim removed while the hook stays")
	}

	if _, err := e.a.UninstallSelection(app.Selection{Key: "fake-hook@user"}, false); err != nil {
		t.Fatal(err)
	}
	if exists(shim) {
		t.Error("shim remains")
	}
	for _, r := range records(t, e) {
		if r.Path == shim {
			t.Errorf("shim record remains: %+v", r)
		}
		if r.Kind == manifest.KindJSONHook {
			t.Errorf("hook record remains: %+v", r)
		}
	}
}

func removalsAt(plan app.Plan, path string) int {
	n := 0
	for _, o := range removals(plan) {
		if o.Op.Path == path || (o.Record != nil && o.Record.Path == path) {
			n++
		}
	}
	return n
}

func TestShimReconcileOnFullAndPartialPlans(t *testing.T) {
	skipOnWindows(t)
	hookCfg := cfgWith(entry("fake-hook", "", tiers.Claude), entry("fake-skill", "", tiers.Claude))

	t.Run("a second full plan keeps the shim unchanged", func(t *testing.T) {
		e := newEnv(t)
		shim := hookcmd.ShimPath(e.a.Paths())
		install(t, e, hookCfg, nil)
		plan, err := e.a.BuildPlan(hookCfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, o := range plan.Ops {
			if o.Op.Kind == manifest.KindFile && o.Op.Path == shim {
				seen++
				if o.Action != ops.ActionUnchanged {
					t.Errorf("shim action = %s", o.Action)
				}
			}
		}
		if seen != 1 {
			t.Errorf("shim ops = %d: %+v", seen, plan.Ops)
		}
		if n := removalsAt(plan, shim); n != 0 {
			t.Errorf("shim removals = %d", n)
		}
	})

	// A dropped entry of a registered item is left to uninstall, so the hook entry is made
	// retired (an item this version does not have) to be removed by a full plan.
	t.Run("a retired hook removes the shim once", func(t *testing.T) {
		e := newEnv(t)
		shim := hookcmd.ShimPath(e.a.Paths())
		install(t, e, hookCfg, nil)
		retire(t, e, "fake-hook", "fake-gone", "")
		cfg := cfgWith(entry("fake-skill", "", tiers.Claude))
		plan, err := e.a.BuildPlan(cfg, nil)
		if err != nil {
			t.Fatal(err)
		}
		if n := removalsAt(plan, shim); n != 1 {
			t.Fatalf("shim removals = %d: %+v", n, plan.Ops)
		}
		hooks := 0
		for _, o := range removals(plan) {
			if o.Record != nil && o.Record.Kind == manifest.KindJSONHook {
				hooks++
			}
		}
		if hooks != 1 {
			t.Errorf("hook removals = %d", hooks)
		}
		if _, err := e.a.Apply(cfg, plan); err != nil {
			t.Fatal(err)
		}
		if exists(shim) {
			t.Error("shim remains")
		}
	})

	t.Run("a partial plan leaves the hook and shim alone", func(t *testing.T) {
		e := newEnv(t)
		shim := hookcmd.ShimPath(e.a.Paths())
		install(t, e, hookCfg, nil)
		plan, err := e.a.BuildPlan(hookCfg, []string{"fake-skill@user"})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range removals(plan) {
			t.Errorf("unexpected removal: %+v", o)
		}
		if n := removalsAt(plan, shim); n != 0 {
			t.Errorf("shim removals = %d", n)
		}
	})
}

func TestLadderRecordFilter(t *testing.T) {
	e := newEnv(t)
	file := e.a.Paths().StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	rec := func(rt tiers.Runtime, component, path string) *manifest.Record {
		return &manifest.Record{Kind: manifest.KindFile, Runtime: rt, Component: component, Path: path, Label: path, Item: str(manifest.LadderItem)}
	}
	skill := filepath.Join(e.home, "ladder", "skill")
	codex := filepath.Join(e.home, "ladder", "codex")
	agents := filepath.Join(e.home, "ladder", "agents")
	m.Records = append(m.Records,
		rec(tiers.Claude, "skill", skill),
		rec(tiers.Codex, "skill", codex),
		rec(tiers.Claude, "agents", agents),
	)
	if err := manifest.Save(file, m); err != nil {
		t.Fatal(err)
	}
	cfg := cfgWith(config.Entry{Item: config.LadderItem, Runtimes: []tiers.Runtime{tiers.Claude}})
	cfg.Components = []string{"skill"}
	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if removalsAt(plan, skill) != 1 {
		t.Errorf("claude skill record not removed: %+v", plan.Ops)
	}
	if removalsAt(plan, codex) != 0 {
		t.Errorf("codex record removed though not a ladder runtime: %+v", plan.Ops)
	}
	if removalsAt(plan, agents) != 0 {
		t.Errorf("agents record removed though not a component: %+v", plan.Ops)
	}
}

func TestDetect(t *testing.T) {
	e := newEnv(t)
	e.found["codex"] = true
	if err := os.MkdirAll(e.a.Paths().RuntimeDir(tiers.OpenCode), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range e.a.Detect() {
		switch d.Runtime {
		case tiers.Codex:
			if !d.Bin || d.Dir {
				t.Errorf("codex = %+v", d)
			}
		case tiers.OpenCode:
			if d.Bin || !d.Dir {
				t.Errorf("opencode = %+v", d)
			}
		}
	}
	got := e.a.DetectedRuntimes()
	if want := []tiers.Runtime{tiers.OpenCode, tiers.Codex}; !slices.Equal(got, want) {
		t.Errorf("detected = %v, want %v", got, want)
	}
}

func TestStatus(t *testing.T) {
	e := newEnv(t)
	install(t, e, cfgWith(entry("fake-skill", "", tiers.Claude)), nil)
	state := func() ops.RecordState {
		st, err := e.a.Status()
		if err != nil {
			t.Fatal(err)
		}
		if len(st) != 1 {
			t.Fatalf("status = %+v", st)
		}
		return st[0].State
	}
	if got := state(); got != ops.StateOK {
		t.Errorf("after apply: %s", got)
	}
	skill := skillPath(e, tiers.Claude, "")
	put(t, skill, "edited\n")
	if got := state(); got != ops.StateDrifted {
		t.Errorf("after edit: %s", got)
	}
	if err := os.Remove(skill); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != ops.StateMissing {
		t.Errorf("after delete: %s", got)
	}
}
