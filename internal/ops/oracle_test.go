package ops

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// TestMatchesTypeScript replays testdata/scenarios.json through the Engine and compares every
// step with testdata/expected.json, which oracle.ts recorded from the TypeScript src/ops.ts.
// Paths and backup stamps are normalized the way the oracle does, and record versions become
// "<version>". Nothing else is normalized: error texts are not recorded (only how many ops
// failed), and the one OS-dependent note, "could not restore the symlink", is compared whole
// because every scenario hits its deterministic "something else is there now" ending.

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
	Kind        string      `json:"kind"`
	Runtime     string      `json:"runtime"`
	Component   string      `json:"component"`
	Path        string      `json:"path"`
	Label       string      `json:"label"`
	Item        string      `json:"item"`
	Content     string      `json:"content"`
	Executable  bool        `json:"executable"`
	Markers     [][2]string `json:"markers"`
	Conflict    string      `json:"conflict"`
	Key         string      `json:"key"`
	Value       string      `json:"value"`
	RequireFile bool        `json:"requireFile"`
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

type stepSpec struct {
	Plan         []opSpec          `json:"plan"`
	Dry          bool              `json:"dry"`
	PlanRemovals *filterSpec       `json:"plan_removals"`
	Edit         map[string]string `json:"edit"`
	Uninstall    *filterSpec       `json:"uninstall"`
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
	return func(s string) string {
		s = strings.ReplaceAll(s, home, "\x01")
		s = stampHomeRE.ReplaceAllString(s, "$1/\x01")
		s = strings.ReplaceAll(s, "\x01/", "~/")
		s = strings.ReplaceAll(s, "\x01", "$HOME")
		return stampRE.ReplaceAllString(s, "<stamp>")
	}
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

func (o opSpec) toOp(home string) manifest.Op {
	op := manifest.Op{
		Kind:             manifest.Kind(o.Kind),
		Runtime:          tiers.Runtime(o.Runtime),
		Component:        o.Component,
		Path:             filepath.Join(home, o.Path),
		Label:            o.Label,
		Item:             o.Item,
		Content:          strings.ReplaceAll(o.Content, "$HOME", home),
		Executable:       o.Executable,
		Conflict:         o.Conflict,
		Key:              o.Key,
		FrontmatterValue: o.Value,
		RequireFile:      o.RequireFile,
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
	if err := os.WriteFile(p, []byte(strings.ReplaceAll(content, "$HOME", home)), 0o644); err != nil {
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
	for _, sc := range scenarios {
		exp, ok := want[sc.Name]
		if !ok {
			t.Fatalf("no expected output for %s", sc.Name)
		}
		t.Run(sc.Name, func(t *testing.T) {
			t.Parallel()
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
					var plan []Planned
					if step.Plan != nil {
						got.Step = "plan"
						if step.Dry {
							got.Step = "plan-dry"
						}
						set := newRecordSet(m.Records)
						for _, o := range step.Plan {
							op := o.toOp(home)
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
								plan = append(plan, PlanRemoval(r))
							}
						}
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
				compareStep(t, i+1, got.Step, gotAny, exp[i])
			}
		})
	}
}

// compareStep reports each differing top-level field of one step.
func compareStep(t *testing.T, n int, name string, got, want any) {
	t.Helper()
	g, _ := got.(map[string]any)
	w, _ := want.(map[string]any)
	if reflect.DeepEqual(g, w) {
		return
	}
	keys := make([]string, 0, len(w))
	for k := range w {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if reflect.DeepEqual(g[k], w[k]) {
			continue
		}
		gj, _ := json.MarshalIndent(g[k], "", " ")
		wj, _ := json.MarshalIndent(w[k], "", " ")
		t.Errorf("step %d (%s) field %s differs:\n got: %s\nwant: %s", n, name, k, gj, wj)
	}
}
