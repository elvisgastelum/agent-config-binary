package brief_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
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
	"github.com/elvisgastelum/agent-config/internal/items/brief"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const briefID = "brief"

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

func install(t *testing.T, e *env, cfg config.Config) app.Plan {
	t.Helper()
	plan, err := e.a.BuildPlan(cfg, nil)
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

type scenario struct {
	Name     string
	Item     string
	Scope    string
	Runtimes []tiers.Runtime
	Settings []string
}

func loadScenario(t *testing.T, name string) scenario {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenBase, name, "scenario.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s scenario
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// entryOf is the scenario's catalog entry; project scope installs into project.
func entryOf(t *testing.T, s scenario, project string) config.Entry {
	t.Helper()
	if len(s.Settings) != 0 {
		t.Fatalf("%s: settings %v are not supported by this test", s.Name, s.Settings)
	}
	e := config.Entry{Item: s.Item, Runtimes: s.Runtimes}
	if s.Scope == "project" {
		e.Project = project
	}
	return e
}

// blob is a recorded file's content with the sandbox paths still normalised.
func blob(t *testing.T, sha string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(goldenBase, "_blobs", sha))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func normalise(t *testing.T, e *env, text string) string {
	t.Helper()
	text = strings.ReplaceAll(strings.ReplaceAll(text, e.proj, "<PROJECT>"), e.home, "<HOME>")
	if runtime.GOOS == "windows" {
		// The intended Windows difference: the Git for Windows paragraph. Text that has the
		// TypeScript paragraph must have the Windows one too, so a missing one fails.
		if strings.Contains(text, content.PythonFallback) && !strings.Contains(text, content.PythonFallbackWindows) {
			t.Errorf("text has the store fallback paragraph without the Windows one (content.PythonFallbackWindows)")
		}
		text = strings.ReplaceAll(text, content.PythonFallbackWindows, content.PythonFallback)
	}
	return text
}

func (e *env) goTree(t *testing.T) tree {
	t.Helper()
	tr := tree{}
	walkTree(t, tr, "HOME", e.home)
	walkTree(t, tr, "PROJECT", e.proj)
	return tr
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

// guardKeys is the TypeScript brief guard script and its directories, which Go replaces with
// `agi hook brief-guard`.
func guardKeys(prefix string) []string {
	return []string{
		prefix + "/.claude/hooks/",
		prefix + "/.claude/hooks/agent-config/",
		prefix + "/.claude/hooks/agent-config/brief-guard.mjs",
	}
}

// compareTree reports every difference between the Go tree and the recorded one as an error
// keyed <scenario>/<step>/<tree key>. The known deviations are taken out of both trees, to be
// asserted by the caller.
func compareTree(t *testing.T, e *env, name, step string, want, got tree, skip map[string]bool) {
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
		if runtime.GOOS == "windows" {
			// Windows reports 0666 for writable files and has no exec bit: only the write bit is comparable.
			wm, werr := strconv.ParseUint(mode, 8, 32)
			gm, gerr := strconv.ParseUint(g.line, 8, 32)
			if werr != nil || gerr != nil || wm&0o200 != gm&0o200 {
				t.Errorf("write bit differs: %s: want %s, got %s", label(k), mode, g.line)
			}
		} else if g.line != mode {
			t.Errorf("mode differs: %s: want %s, got %s", label(k), mode, g.line)
		}
		b, err := os.ReadFile(g.file)
		if err != nil {
			t.Fatal(err)
		}
		if diff := golden.UnifiedDiff("golden", "go", blob(t, sha), normalise(t, e, string(b))); diff != "" {
			t.Errorf("content differs: %s\n%s", label(k), diff)
		}
	}
	for _, k := range got.keys() {
		if _, ok := want[k]; !ok && !ignored(k) && !skip[k] {
			t.Errorf("extra: %s", label(k))
		}
	}
}

// checkClaudeSettings compares the recorded settings.json after swapping its guard hook for
// the exec form Go writes, so every other byte of the file is held to the recording.
func checkClaudeSettings(t *testing.T, e *env, label, wantSha, file, command string) {
	t.Helper()
	var want, got map[string]any
	if err := json.Unmarshal([]byte(blob(t, wantSha)), &want); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if runtime.GOOS != "windows" {
		// The JSON text escapes a Windows path's backslashes, so there the sandbox paths stay
		// as written and the caller passes the command the same way.
		text = normalise(t, e, text)
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	// The Windows matcher adds PowerShell right after Bash and is otherwise the recorded one.
	tsMatcher := brief.GuardMatcher
	if runtime.GOOS == "windows" {
		tsMatcher = strings.Replace(brief.GuardMatcher, "|Bash|PowerShell|", "|Bash|", 1)
	}
	exec := map[string]any{"type": "command", "command": command, "args": []any{"hook", brief.GuardHook}, "onFailure": "block"}
	swapped := 0
	groups, _ := want["hooks"].(map[string]any)["PreToolUse"].([]any)
	for _, g := range groups {
		group := g.(map[string]any)
		hooks := group["hooks"].([]any)
		for i, h := range hooks {
			if c, _ := h.(map[string]any)["command"].(string); strings.Contains(c, "brief-guard.mjs") {
				if group["matcher"] != tsMatcher {
					t.Errorf("%s: recorded matcher %v != GuardMatcher", label, group["matcher"])
				}
				group["matcher"] = brief.GuardMatcher
				hooks[i] = exec
				swapped++
			}
		}
	}
	if swapped != 1 {
		t.Fatalf("%s: recorded settings hold %d guard hooks", label, swapped)
	}
	if !reflect.DeepEqual(want, got) {
		w, _ := json.MarshalIndent(want, "", "  ")
		g, _ := json.MarshalIndent(got, "", "  ")
		t.Errorf("settings differ: %s\n%s", label, golden.UnifiedDiff("golden", "go", string(w), string(g)))
	}
}

func TestGoldenBase(t *testing.T) {
	for _, rt := range []string{"claude", "codex", "opencode", "pi"} {
		for _, scope := range []string{"user", "project"} {
			name := "brief-" + scope + "-" + rt
			t.Run(name, func(t *testing.T) {
				if runtime.GOOS == "windows" && scope == "user" {
					t.Skip("Windows gap: the user-scope skill text names the briefs folder as the absolute C:\\... path, not ~/.local/state/agent-config/briefs, because briefDirText (brief.go) abbreviates only a path under home+\"/\" (RIG-110)")
				}
				checkScenario(t, name)
			})
		}
	}
}

func checkScenario(t *testing.T, name string) {
	s := loadScenario(t, name)
	e := newEnv(t)
	entry := entryOf(t, s, e.proj)
	cfg := cfgWith(entry)
	claude := len(s.Runtimes) == 1 && s.Runtimes[0] == tiers.Claude
	user := s.Scope == "user"
	prefix := "HOME"
	if !user {
		prefix = "PROJECT"
	}
	// What Go does differently from the recorded TypeScript run.
	skip := map[string]bool{}
	var shim []string
	if claude {
		for _, k := range guardKeys(prefix) {
			skip[k] = true
		}
		skip[prefix+"/.claude/settings.json"] = true
	}
	if claude && user {
		shim = shimKeys(e)
		for _, k := range shim {
			skip[k] = true
		}
	}

	check := func(step string, got tree) {
		want := parseTree(t, filepath.Join(goldenBase, name, step, "tree.txt"))
		compareTree(t, e, name, step, want, got, skip)
		if !claude {
			return
		}
		settingsKey := prefix + "/.claude/settings.json"
		_, sha, _ := strings.Cut(want[settingsKey].line, "\t")
		if step == "08-uninstall" {
			if _, ok := got[settingsKey]; ok {
				t.Errorf("%s/%s/%s: settings.json still exists", name, step, settingsKey)
			}
			for _, k := range append(guardKeys(prefix), shim...) {
				if _, ok := got[k]; ok && !ignored(k) {
					t.Errorf("%s/%s/%s: still exists", name, step, k)
				}
			}
			return
		}
		command := "agi"
		if user {
			command = hookcmd.ShimPath(e.a.Paths())
		}
		file := filepath.Join(e.home, ".claude", "settings.json")
		if !user {
			file = filepath.Join(e.proj, ".claude", "settings.json")
		}
		if runtime.GOOS != "windows" {
			command = normalise(t, e, command)
		}
		checkClaudeSettings(t, e, name+"/"+step+"/"+settingsKey, sha, file, command)
		if _, ok := got[prefix+"/.claude/hooks/agent-config/brief-guard.mjs"]; ok {
			t.Errorf("%s/%s: brief-guard.mjs written", name, step)
		}
		if user {
			g, ok := got[shim[len(shim)-1]]
			if !ok || g.line != "0755" {
				t.Errorf("%s/%s: shim = %+v, want 0755", name, step, g)
			}
		} else if len(shimKeys(e)) > 0 {
			if _, ok := got[shimKeys(e)[len(shimKeys(e))-1]]; ok {
				t.Errorf("%s/%s: project scope wrote the shim", name, step)
			}
		}
	}

	install(t, e, cfg)
	check("01-apply", e.goTree(t))

	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range plan.Ops {
		if o.Action != ops.ActionUnchanged && o.Action != ops.ActionSkip {
			t.Errorf("re-apply plans %s %s (%s)", o.Action, o.Op.Path, o.Reason)
		}
	}
	install(t, e, cfg)
	check("02-reapply", e.goTree(t))

	out, err := e.a.UninstallSelection(app.Selection{Key: catalog.EntryKey(entry.Item, entry.Project)}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.RestoreErrors) != 0 || len(out.Kept()) != 0 {
		t.Errorf("uninstall: %+v", out)
	}
	check("08-uninstall", e.goTree(t))
}

func TestKickOffRenamed(t *testing.T) {
	e := newEnv(t)
	cfgFile := e.a.Paths().ConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfgFile), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "catalog": []any{map[string]any{
		"item":     "kick-off",
		"project":  e.proj,
		"runtimes": []string{"claude", "codex"},
		"settings": map[string]string{"b": "2", "a": "1"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgFile, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := e.a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Catalog) != 1 || loaded.Catalog[0].Item != briefID {
		t.Fatalf("catalog = %+v", loaded.Catalog)
	}
	got := loaded.Catalog[0]
	if got.Project != e.proj || !reflect.DeepEqual(got.Runtimes, []tiers.Runtime{tiers.Claude, tiers.Codex}) {
		t.Errorf("entry = %+v", got)
	}
	if v, ok := got.Settings.Get("a"); !ok || v != "1" {
		t.Errorf("setting a = %q, %v", v, ok)
	}
	if v, ok := got.Settings.Get("b"); !ok || v != "2" {
		t.Errorf("setting b = %q, %v", v, ok)
	}
	direct := config.Entry{Item: briefID, Project: e.proj, Runtimes: got.Runtimes, Settings: got.Settings}
	fromKickOff, err := e.a.BuildPlan(loaded, nil)
	if err != nil {
		t.Fatal(err)
	}
	fromBrief, err := e.a.BuildPlan(cfgWith(direct), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromBrief.Ops) == 0 || !reflect.DeepEqual(fromKickOff.Ops, fromBrief.Ops) {
		t.Errorf("kick-off plans %d ops, brief plans %d; they differ", len(fromKickOff.Ops), len(fromBrief.Ops))
	}

	// An install the old kick-off item made, under its own skill folder, is retired by a plan
	// that has the brief entry. The records keep the same path and key when only the item is
	// renamed, so the old files are put in their own folder for this.
	e = newEnv(t)
	cfg := cfgWith(config.Entry{Item: briefID, Runtimes: []tiers.Runtime{tiers.Codex}})
	install(t, e, cfg)
	skills := filepath.Join(e.home, ".codex", "skills")
	if err := os.Rename(filepath.Join(skills, "brief"), filepath.Join(skills, "kick-off")); err != nil {
		t.Fatal(err)
	}
	retire(t, e, briefID, "kick-off")

	plan, err := e.a.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	removed := 0
	for _, o := range plan.Ops {
		if o.Action == ops.ActionRemove && o.Record != nil && o.Record.Item != nil && strings.HasPrefix(*o.Record.Item, "kick-off@") {
			removed++
		}
	}
	if removed != 2 {
		t.Errorf("%d kick-off records planned for removal, want 2", removed)
	}
	res, err := e.a.Apply(cfg, plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 {
		t.Fatalf("apply errors: %v", res.Errors)
	}
	m, err := manifest.Load(e.a.Paths().StatePaths().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	briefRecords := 0
	for _, r := range m.Records {
		if r.Item == nil {
			continue
		}
		if strings.HasPrefix(*r.Item, "kick-off@") {
			t.Errorf("kick-off record remains: %s %s", *r.Item, r.Path)
		}
		if strings.HasPrefix(*r.Item, briefID+"@") {
			briefRecords++
		}
	}
	if briefRecords != 2 {
		t.Errorf("%d brief records after the retire, want 2", briefRecords)
	}
	for _, f := range []string{"brief/SKILL.md", "brief/agents/openai.yaml"} {
		if _, err := os.Stat(filepath.Join(skills, f)); err != nil {
			t.Errorf("brief file missing: %v", err)
		}
	}
	// The removal leaves the old folder's empty directories; only its files must be gone.
	err = filepath.WalkDir(filepath.Join(skills, "kick-off"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			t.Errorf("kick-off file remains: %s", p)
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// retire renames the item of every record named from to to and moves its skill path with it.
func retire(t *testing.T, e *env, from, to string) {
	t.Helper()
	file := e.a.Paths().StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range m.Records {
		if r.Item != nil && strings.HasPrefix(*r.Item, from+"@") {
			s := to + (*r.Item)[len(from):]
			r.Item = &s
			r.Path = strings.Replace(r.Path, filepath.FromSlash("/skills/"+from+"/"), filepath.FromSlash("/skills/"+to+"/"), 1)
		}
	}
	if err := manifest.Save(file, m); err != nil {
		t.Fatal(err)
	}
}
