package ops

import (
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// TestMatchesTypeScript replays testdata/scenarios.json through the Engine and compares every
// step with testdata/expected.json, which a Node oracle (no longer kept in this repository)
// recorded from the TypeScript src/ops.ts.
// Paths and backup stamps are normalized the way the oracle does, and record versions become
// "<version>". Nothing else is normalized: error texts are not recorded (only how many ops
// failed), and the one OS-dependent note, "could not restore the symlink", is compared whole
// because every scenario hits its deterministic "something else is there now" ending.
//
// Go deliberately differs from TypeScript when a plan swaps a json-hook command (the
// hook-command-swap* scenarios). Those differences are listed in testdata/differences/*.yaml,
// the same list internal/golden uses. Each mismatch gets the key <scenario>/<step>/<field>, with
// <step> counted from 1 and <field> one of step, planned, notes, errors, undo, manifest or
// tree/<relative path>. A listed mismatch passes, an unlisted one fails, and an in-scope entry
// that matched no mismatch is stale and fails.

type setupSpec struct {
	Files    map[string]fileSpec `json:"files"`
	Dirs     []string            `json:"dirs"`
	Symlinks map[string]string   `json:"symlinks"`
}

type fileSpec struct {
	Content string `json:"content"`
	Mode    string `json:"mode"`
}

type opSpec struct {
	Kind       string      `json:"kind"`
	Runtime    string      `json:"runtime"`
	Component  string      `json:"component"`
	Path       string      `json:"path"`
	Label      string      `json:"label"`
	Item       string      `json:"item"`
	Content    string      `json:"content"`
	Executable bool        `json:"executable"`
	Markers    [][2]string `json:"markers"`
	Conflict   string      `json:"conflict"`
	Key        string      `json:"key"`
	// Value is a string for a frontmatter op and any JSON for a json-set op; its literal text
	// is kept so number literals and key order survive.
	Value         json.RawMessage `json:"value"`
	RequireFile   bool            `json:"requireFile"`
	Pointer       []string        `json:"pointer"`
	RequireParent bool            `json:"requireParent"`
	Event         string          `json:"event"`
	Matcher       string          `json:"matcher"`
	Command       string          `json:"command"`
}

// filterSpec is `true` or {path, runtime}.
type filterSpec struct {
	all     bool
	Path    string `json:"path"`
	Runtime string `json:"runtime"`
	Force   bool   `json:"force"`
}

func (f *filterSpec) UnmarshalJSON(b []byte) error {
	if string(b) == "true" {
		f.all = true
		return nil
	}
	type plain filterSpec
	return json.Unmarshal(b, (*plain)(f))
}

// expectSpec holds extra assertions on the Go result of a step, on top of the comparison with
// the TypeScript output: the file at Path holds every Contains and none of Absent, and the
// manifest holds Records[kind] records of each kind listed.
type expectSpec struct {
	Path     string         `json:"path"`
	Contains []string       `json:"contains"`
	Absent   []string       `json:"absent"`
	Records  map[string]int `json:"records"`
}

type stepSpec struct {
	// RemovalsFirst puts the removals before the ops in the plan, as buildPlan does; the
	// default is the ops first.
	RemovalsFirst bool              `json:"removals_first"`
	Expect        *expectSpec       `json:"expect"`
	Plan          []opSpec          `json:"plan"`
	Dry           bool              `json:"dry"`
	PlanRemovals  *filterSpec       `json:"plan_removals"`
	Edit          map[string]string `json:"edit"`
	Uninstall     *filterSpec       `json:"uninstall"`
}

type scenarioSpec struct {
	Name  string     `json:"name"`
	Setup setupSpec  `json:"setup"`
	Steps []stepSpec `json:"steps"`
}

type plannedOut struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	Reason string `json:"reason"`
}

type undoOut struct {
	Path    string `json:"path"`
	Outcome string `json:"outcome"`
	Note    string `json:"note"`
}

type treeFile struct {
	Content string `json:"content"`
	Mode    string `json:"mode"`
}

type treeOut struct {
	Files     map[string]treeFile `json:"files"`
	Symlinks  map[string]string   `json:"symlinks"`
	EmptyDirs []string            `json:"emptyDirs"`
}

type stepOut struct {
	Step     string       `json:"step"`
	Planned  []plannedOut `json:"planned"`
	Notes    []string     `json:"notes"`
	Errors   int          `json:"errors"`
	Undo     []undoOut    `json:"undo"`
	Tree     treeOut      `json:"tree"`
	Manifest any          `json:"manifest"`
}

var stampRE = regexp.MustCompile(manifest.StampPattern)
var stampHomeRE = regexp.MustCompile("(" + manifest.StampPattern + ")\x01")

// normalizer turns a path-bearing string into the oracle's form: ~/x, $HOME and <stamp>. A
// backup path holds the whole original path after its stamp, so that part reads <stamp>/~/x.
func normalizer(home string) func(string) string {
	win := windowsNormalizer(home)
	return func(s string) string {
		if win != nil {
			s = win.beforeHome(s)
		}
		s = strings.ReplaceAll(s, home, "\x01")
		if win != nil {
			s = win.afterHome(s)
		}
		s = stampHomeRE.ReplaceAllString(s, "$1/\x01")
		s = strings.ReplaceAll(s, "\x01/", "~/")
		s = strings.ReplaceAll(s, "\x01", "$HOME")
		return stampRE.ReplaceAllString(s, "<stamp>")
	}
}

// winNormalizer maps what a Windows run produces onto the POSIX form the oracle recorded: the
// home directory as a JSON-escaped string, the backup layout <stamp>\C\Users\... and the
// backslashes of the paths below the home directory.
type winNormalizer struct {
	home                   string
	escHome                string
	backupPlain, backupEsc *regexp.Regexp
}

var winSegmentsRE = regexp.MustCompile("\x01((?:[\\\\/]{1,2}[^\\\\/\\s\"'\x01]+)*)")

// windowsNormalizer is nil off Windows, so Linux and macOS compare exactly as before.
func windowsNormalizer(home string) *winNormalizer {
	if runtime.GOOS != "windows" {
		return nil
	}
	rel, err := manifest.BackupRel(home)
	if err != nil {
		return nil
	}
	stamp := "(" + manifest.StampPattern + ")"
	return &winNormalizer{
		home:        home,
		escHome:     strings.ReplaceAll(home, `\`, `\\`),
		backupPlain: regexp.MustCompile(stamp + `(?:\\|/)` + regexp.QuoteMeta(rel)),
		backupEsc:   regexp.MustCompile(stamp + `(?:\\\\|/)` + regexp.QuoteMeta(strings.ReplaceAll(rel, `\`, `\\`))),
	}
}

func (w *winNormalizer) beforeHome(s string) string {
	s = w.backupPlain.ReplaceAllStringFunc(s, func(m string) string { return stampRE.FindString(m) + w.home })
	s = w.backupEsc.ReplaceAllStringFunc(s, func(m string) string { return stampRE.FindString(m) + w.escHome })
	return strings.ReplaceAll(s, w.escHome, w.home)
}

// afterHome turns the separators of every path that continues after the home marker into slashes.
func (w *winNormalizer) afterHome(s string) string {
	return winSegmentsRE.ReplaceAllStringFunc(s, func(m string) string {
		return "\x01" + strings.NewReplacer(`\\`, "/", `\`, "/").Replace(m[1:])
	})
}

func readTestdata(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func (o opSpec) toOp(t *testing.T, home string) manifest.Op {
	t.Helper()
	op := manifest.Op{
		Kind:          manifest.Kind(o.Kind),
		Runtime:       tiers.Runtime(o.Runtime),
		Component:     o.Component,
		Path:          filepath.Join(home, o.Path),
		Label:         o.Label,
		Item:          o.Item,
		Content:       strings.ReplaceAll(o.Content, "$HOME", home),
		Executable:    o.Executable,
		Conflict:      o.Conflict,
		Key:           o.Key,
		RequireFile:   o.RequireFile,
		Pointer:       o.Pointer,
		RequireParent: o.RequireParent,
		Event:         o.Event,
		Matcher:       o.Matcher,
		Command:       strings.ReplaceAll(o.Command, "$HOME", home),
	}
	if len(o.Value) > 0 {
		switch op.Kind {
		case manifest.KindJSONSet:
			v, err := jsonc.ParseJSON("value", string(o.Value))
			if err != nil {
				t.Fatal(err)
			}
			op.Value = v
		default:
			if err := json.Unmarshal(o.Value, &op.FrontmatterValue); err != nil {
				t.Fatal(err)
			}
		}
	}
	if o.Markers != nil {
		op.Markers = manifest.Markers(o.Markers)
	}
	return op
}

func writeFixture(t *testing.T, home, rel, content, mode string) {
	t.Helper()
	p := filepath.Join(home, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	fixtureHome := home
	if runtime.GOOS == "windows" && strings.HasSuffix(rel, ".json") {
		// a Windows path inside a JSON string needs its backslashes escaped.
		fixtureHome = strings.ReplaceAll(home, `\`, `\\`)
	}
	if err := os.WriteFile(p, []byte(strings.ReplaceAll(content, "$HOME", fixtureHome)), 0o644); err != nil {
		t.Fatal(err)
	}
	if mode != "" {
		m, err := strconv.ParseUint(mode, 8, 32)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, os.FileMode(m)); err != nil {
			t.Fatal(err)
		}
	}
}

func snapshotTree(t *testing.T, home, manifestPath string, norm func(string) string) treeOut {
	t.Helper()
	out := treeOut{Files: map[string]treeFile{}, Symlinks: map[string]string{}, EmptyDirs: []string{}}
	err := filepath.WalkDir(home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(home, p)
		key := norm(rel)
		if runtime.GOOS == "windows" {
			key = filepath.ToSlash(key)
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			out.Symlinks[key] = norm(target)
		case d.IsDir():
			entries, err := os.ReadDir(p)
			if err != nil {
				return err
			}
			if len(entries) == 0 && p != home {
				out.EmptyDirs = append(out.EmptyDirs, key)
			}
		case p != manifestPath:
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if _, dup := out.Files[key]; dup {
				t.Fatalf("tree key collision on %s", key)
			}
			out.Files[key] = treeFile{Content: norm(string(b)), Mode: leftPad(strconv.FormatUint(uint64(info.Mode().Perm()), 8))}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out.EmptyDirs)
	return out
}

// stepClock hands out a new second on every call, so no two backups share a stamp.
func stepClock(n *int) func() time.Time {
	return func() time.Time {
		*n++
		return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(*n) * time.Second)
	}
}

func leftPad(s string) string {
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

func walkStrings(v any, norm func(string) string) any {
	switch x := v.(type) {
	case string:
		return norm(x)
	case []any:
		for i := range x {
			x[i] = walkStrings(x[i], norm)
		}
		return x
	case map[string]any:
		for k := range x {
			x[k] = walkStrings(x[k], norm)
		}
		return x
	}
	return v
}

func readManifestJSON(t *testing.T, path string, norm func(string) string) any {
	t.Helper()
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(b, &data); err != nil {
		t.Fatal(err)
	}
	records, _ := data["records"].([]any)
	for _, r := range records {
		if m, ok := r.(map[string]any); ok {
			if _, has := m["version"]; has {
				m["version"] = "<version>"
			}
		}
	}
	// Member order is part of the manifest text, so compare each record's key order too.
	var recordKeys []any
	if root, errs := jsonc.Parse(string(b), nil); len(errs) == 0 && root != nil {
		for _, m := range root.Members {
			if m.Key != "records" {
				continue
			}
			for _, rec := range m.Value.Items {
				keys := []any{}
				for _, rm := range rec.Members {
					keys = append(keys, rm.Key)
				}
				recordKeys = append(recordKeys, keys)
			}
		}
	}
	if recordKeys == nil {
		recordKeys = []any{}
	}
	data["recordKeys"] = recordKeys
	return walkStrings(data, norm)
}

func (f *filterSpec) match(home string) func(*manifest.Record) bool {
	return func(r *manifest.Record) bool {
		if f.all {
			return true
		}
		return (f.Path == "" || r.Path == filepath.Join(home, f.Path)) &&
			(f.Runtime == "" || string(r.Runtime) == f.Runtime)
	}
}

func TestMatchesTypeScript(t *testing.T) {
	var scenarios []scenarioSpec
	var want map[string][]any
	readTestdata(t, "scenarios.json", &scenarios)
	readTestdata(t, "expected.json", &want)
	root, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	listed, err := golden.LoadDifferences(filepath.Join(root, "testdata", "differences"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sc := range scenarios {
		exp, ok := want[sc.Name]
		if !ok {
			t.Fatalf("no expected output for %s", sc.Name)
		}
		t.Run(sc.Name, func(t *testing.T) {
			t.Parallel()
			var scoped []golden.Entry
			for _, e := range listed {
				if entryInScope(e, sc.Name) {
					scoped = append(scoped, e)
				}
			}
			used := make([]bool, len(scoped))
			defer func() {
				for i, e := range scoped {
					if !used[i] {
						t.Errorf("stale difference entry %q in %s matched no mismatch; delete it", e.Path, e.File)
					}
				}
			}()
			home := t.TempDir()
			norm := normalizer(home)
			p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
			manifestPath := p.StatePaths().Manifest
			clock := 0
			e := &Engine{Paths: p, Version: "9.9.9", Now: stepClock(&clock)}

			for _, d := range sc.Setup.Dirs {
				if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			for rel, f := range sc.Setup.Files {
				writeFixture(t, home, rel, f.Content, f.Mode)
			}
			for rel, target := range sc.Setup.Symlinks {
				link := filepath.Join(home, rel)
				if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(strings.ReplaceAll(target, "$HOME", home), link); err != nil {
					t.Fatal(err)
				}
			}

			if len(exp) != len(sc.Steps) {
				t.Fatalf("expected has %d steps, scenario has %d", len(exp), len(sc.Steps))
			}
			for i, step := range sc.Steps {
				got := stepOut{Planned: []plannedOut{}, Notes: []string{}, Undo: []undoOut{}}
				switch {
				case step.Plan != nil || step.PlanRemovals != nil:
					m, err := manifest.Load(manifestPath)
					if err != nil {
						t.Fatal(err)
					}
					var plan, removals []Planned
					if step.Plan != nil {
						got.Step = "plan"
						if step.Dry {
							got.Step = "plan-dry"
						}
						set := newRecordSet(m.Records)
						for _, o := range step.Plan {
							op := o.toOp(t, home)
							planned, err := e.PlanOp(op, set.get(manifest.OpKey(op)))
							if err != nil {
								t.Fatal(err)
							}
							plan = append(plan, planned)
						}
					}
					if step.PlanRemovals != nil {
						if step.Plan == nil {
							got.Step = "plan_removals"
						}
						match := step.PlanRemovals.match(home)
						for _, r := range m.Records {
							if match(r) {
								removals = append(removals, PlanRemoval(r))
							}
						}
					}
					if step.RemovalsFirst {
						plan = append(removals, plan...)
					} else {
						plan = append(plan, removals...)
					}
					for _, pl := range plan {
						got.Planned = append(got.Planned, plannedOut{Path: norm(pl.Op.Path), Action: string(pl.Action), Reason: norm(pl.Reason)})
					}
					if !step.Dry {
						res, err := e.ApplyPlan(plan)
						if err != nil {
							t.Fatal(err)
						}
						for _, n := range res.Notes {
							got.Notes = append(got.Notes, norm(n))
						}
						got.Errors = len(res.Errors)
					}
				case step.Edit != nil:
					got.Step = "edit"
					for rel, content := range step.Edit {
						writeFixture(t, home, rel, content, "")
					}
				case step.Uninstall != nil:
					got.Step = "uninstall"
					if step.Uninstall.Force {
						got.Step = "uninstall-force"
					}
					results, err := e.Uninstall(step.Uninstall.match(home), step.Uninstall.Force)
					if err != nil {
						t.Fatal(err)
					}
					for _, r := range results {
						got.Undo = append(got.Undo, undoOut{Path: norm(r.Record.Path), Outcome: string(r.Outcome), Note: norm(r.Note)})
					}
				}
				got.Tree = snapshotTree(t, home, manifestPath, norm)
				got.Manifest = readManifestJSON(t, manifestPath, norm)

				// Compare as generic JSON so null versus empty does not matter (record key order is compared through recordKeys).
				gb, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				var gotAny any
				if err := json.Unmarshal(gb, &gotAny); err != nil {
					t.Fatal(err)
				}
				for _, m := range compareStep(sc.Name, i+1, gotAny, exp[i]) {
					idx := -1
					for j, e := range scoped {
						if golden.MatchPath(e.Path, m.key) {
							idx = j
							break
						}
					}
					if idx >= 0 {
						used[idx] = true
						continue
					}
					t.Errorf("step %d (%s) %s differs:\n got: %s\nwant: %s", i+1, got.Step, m.key, m.got, m.want)
				}
				if step.Expect != nil {
					checkExpect(t, home, manifestPath, step.Expect)
				}
			}
		})
	}
}

// entryInScope mirrors internal/golden: the first segment of the entry path matches the scenario.
func entryInScope(e golden.Entry, scenario string) bool {
	first, _, _ := strings.Cut(e.Path, "/")
	if first == "**" {
		return true
	}
	ok, err := path.Match(first, scenario)
	return err == nil && ok
}

type mismatch struct {
	key       string
	got, want string
}

func pretty(v any) string {
	b, _ := json.MarshalIndent(v, "", " ")
	return string(b)
}

// compareStep returns one mismatch per differing field of one step: step, planned, notes,
// errors, undo and manifest as a whole, and tree/<relative path> for each tree entry.
func compareStep(scenario string, n int, got, want any) []mismatch {
	g, _ := got.(map[string]any)
	w, _ := want.(map[string]any)
	prefix := scenario + "/" + strconv.Itoa(n) + "/"
	var out []mismatch
	fields := make([]string, 0, len(w))
	for k := range w {
		fields = append(fields, k)
	}
	sort.Strings(fields)
	for _, k := range fields {
		if reflect.DeepEqual(g[k], w[k]) {
			continue
		}
		if k == "tree" {
			out = append(out, compareTree(prefix+"tree/", g[k], w[k])...)
			continue
		}
		out = append(out, mismatch{prefix + k, pretty(g[k]), pretty(w[k])})
	}
	return out
}

// compareTree reports each file, symlink and empty directory that differs or is on one side only.
func compareTree(prefix string, got, want any) []mismatch {
	g, _ := got.(map[string]any)
	w, _ := want.(map[string]any)
	byPath := map[string]*mismatch{}
	note := func(rel, gv, wv string) {
		if m, ok := byPath[rel]; ok {
			m.got += "\n" + gv
			m.want += "\n" + wv
			return
		}
		byPath[rel] = &mismatch{prefix + rel, gv, wv}
	}
	for _, section := range []string{"files", "symlinks"} {
		gm, _ := g[section].(map[string]any)
		wm, _ := w[section].(map[string]any)
		for rel, gv := range gm {
			if wv, ok := wm[rel]; !ok || !(reflect.DeepEqual(gv, wv) || sameContentOnWindows(gv, wv)) {
				wtext := "(absent)"
				if ok {
					wtext = pretty(wv)
				}
				note(rel, pretty(gv), wtext)
			}
		}
		for rel, wv := range wm {
			if _, ok := gm[rel]; !ok {
				note(rel, "(absent)", pretty(wv))
			}
		}
	}
	set := func(v any) map[string]bool {
		out := map[string]bool{}
		list, _ := v.([]any)
		for _, x := range list {
			if s, ok := x.(string); ok {
				out[s] = true
			}
		}
		return out
	}
	ge, we := set(g["emptyDirs"]), set(w["emptyDirs"])
	for rel := range ge {
		if !we[rel] {
			note(rel, "empty directory", "(absent)")
		}
	}
	for rel := range we {
		if !ge[rel] {
			note(rel, "(absent)", "empty directory")
		}
	}
	rels := make([]string, 0, len(byPath))
	for rel := range byPath {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	out := make([]mismatch, 0, len(rels))
	for _, rel := range rels {
		out = append(out, *byPath[rel])
	}
	return out
}

// sameContentOnWindows reports two tree files whose content is equal and whose modes differ:
// Windows has no exec bit and reports 0666 or 0444, so there only the write bit (mode&0o200) is
// compared and the exec, group and other bits are ignored.
func sameContentOnWindows(got, want any) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	g, gok := got.(map[string]any)
	w, wok := want.(map[string]any)
	if !gok || !wok {
		return false
	}
	gc, gcok := g["content"].(string)
	wc, wcok := w["content"].(string)
	if !gcok || !wcok || gc != wc {
		return false
	}
	gm, _ := g["mode"].(string)
	wm, _ := w["mode"].(string)
	gb, gerr := strconv.ParseUint(gm, 8, 32)
	wb, werr := strconv.ParseUint(wm, 8, 32)
	return gerr == nil && werr == nil && gb&0o200 == wb&0o200
}

// checkExpect asserts the extra expectations of a step against the Go result.
func checkExpect(t *testing.T, home, manifestPath string, ex *expectSpec) {
	t.Helper()
	if ex.Path != "" {
		b, err := os.ReadFile(filepath.Join(home, ex.Path))
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		for _, c := range ex.Contains {
			if !containsHome(text, c, home) {
				t.Errorf("%s should contain %q:\n%s", ex.Path, c, text)
			}
		}
		for _, a := range ex.Absent {
			if containsHome(text, a, home) {
				t.Errorf("%s should not contain %q:\n%s", ex.Path, a, text)
			}
		}
	}
	if ex.Records != nil {
		m, err := manifest.Load(manifestPath)
		if err != nil {
			t.Fatal(err)
		}
		count := map[string]int{}
		for _, r := range m.Records {
			count[string(r.Kind)]++
		}
		for kind, want := range ex.Records {
			if count[kind] != want {
				t.Errorf("manifest holds %d %s records, want %d", count[kind], kind, want)
			}
		}
	}
}

// containsHome reports whether text holds want with $HOME replaced by home. On Windows the file
// may also hold home as a JSON string, with its backslashes escaped.
func containsHome(text, want, home string) bool {
	if strings.Contains(text, strings.ReplaceAll(want, "$HOME", home)) {
		return true
	}
	return runtime.GOOS == "windows" && strings.Contains(text, strings.ReplaceAll(want, "$HOME", strings.ReplaceAll(home, `\`, `\\`)))
}
