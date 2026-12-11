package ops

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// TestGoldenJSONC drives the json-set and json-hook handlers directly through the Engine and
// compares the settings files and the json records with the TypeScript goldens of the seeded
// commented-JSONC scenarios. The CLI is not ported, so each step is rebuilt from the golden
// manifests: an install plans the removal of the item's records that the step no longer
// lists, then every json record of the step as an op; an uninstall removes the records that
// vanished. Matchers are not recorded in manifests, so they are read from the golden output
// file. Steps without a manifest.json (status) have nothing to apply and are skipped, and
// everything that is not a .json/.jsonc file under .claude/ or .config/opencode/ is ignored.

type goldenScenario struct {
	Seed  []string `json:"seed"`
	Steps []string `json:"steps"`
}

type goldenEnv struct {
	home, project string
	blobs         string
}

func (g goldenEnv) denorm(s string) string {
	return strings.NewReplacer("<HOME>", g.home, "<PROJECT>", g.project).Replace(s)
}

func (g goldenEnv) norm(s string) string {
	s = strings.NewReplacer(g.home, "<HOME>", g.project, "<PROJECT>").Replace(s)
	if runtime.GOOS == "windows" {
		// the golden records POSIX paths: write the separators below <HOME> and <PROJECT> as slashes.
		s = windowsTokenPathRE.ReplaceAllStringFunc(s, filepath.ToSlash)
	}
	return s
}

// windowsTokenPathRE matches a <HOME> or <PROJECT> token with the path that follows it.
var windowsTokenPathRE = regexp.MustCompile(`<(?:HOME|PROJECT)>[^"\s]*`)

func (g goldenEnv) host(key string) string {
	switch {
	case strings.HasPrefix(key, "HOME/"):
		return filepath.Join(g.home, filepath.FromSlash(key[len("HOME/"):]))
	case strings.HasPrefix(key, "PROJECT/"):
		return filepath.Join(g.project, filepath.FromSlash(key[len("PROJECT/"):]))
	}
	return ""
}

// goldenTree maps the JSON/JSONC settings files of a step's tree.txt to their blob sha.
func goldenTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	text, err := os.ReadFile(filepath.Join(dir, "tree.txt"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(text), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 3 || f[1] == "symlink" {
			continue
		}
		p := f[0]
		if !strings.HasSuffix(p, ".json") && !strings.HasSuffix(p, ".jsonc") {
			continue
		}
		if !strings.Contains(p, "/.claude/") && !strings.Contains(p, "/.config/opencode/") {
			continue
		}
		out[p] = f[2]
	}
	return out
}

func (g goldenEnv) blob(t *testing.T, sha string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(g.blobs, sha))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		// a blob is JSON text, where a Windows path needs its backslashes escaped.
		return strings.NewReplacer("<HOME>", jsonEscape(g.home), "<PROJECT>", jsonEscape(g.project)).Replace(string(b))
	}
	return g.denorm(string(b))
}

func jsonEscape(s string) string { return strings.ReplaceAll(s, `\`, `\\`) }

func goldenRecords(t *testing.T, dir string) (records []map[string]json.RawMessage, ok bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, false
	}
	var m struct {
		Records []map[string]json.RawMessage `json:"records"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, r := range m.Records {
		var kind string
		_ = json.Unmarshal(r["kind"], &kind)
		if kind == "json-set" || kind == "json-hook" {
			records = append(records, r)
		}
	}
	return records, true
}

func rawStr(r map[string]json.RawMessage, k string) string {
	var s string
	_ = json.Unmarshal(r[k], &s)
	return s
}

// goldenKey is RecordKey for a golden record whose path and command are already denormalised.
func goldenKey(g goldenEnv, r map[string]json.RawMessage) string {
	third := g.denorm(rawStr(r, "command"))
	if p, ok := r["pointer"]; ok {
		var ptr []string
		_ = json.Unmarshal(p, &ptr)
		third = strings.Join(ptr, "/")
	}
	return rawStr(r, "kind") + "\x00" + g.denorm(rawStr(r, "path")) + "\x00" + third
}

// goldenMatcher finds the matcher of the group holding command under hooks[event].
func goldenMatcher(t *testing.T, content, event, command string) string {
	t.Helper()
	root, err := jsonc.ParseJSON("golden", content)
	if err != nil {
		t.Fatal(err)
	}
	hooks, _ := root.Get("hooks")
	groups, _ := hooks.Get(event)
	if groups != nil {
		for _, grp := range groups.Items {
			list, _ := grp.Get("hooks")
			if list == nil {
				continue
			}
			for _, h := range list.Items {
				if c, ok := h.Get("command"); ok && c.Str == command {
					if m, ok := grp.Get("matcher"); ok {
						return m.Str
					}
					return ""
				}
			}
		}
	}
	t.Fatalf("no group with command %q under hooks.%s in the golden output", command, event)
	return ""
}

func lineDiff(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out strings.Builder
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i++
			j++
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			fmt.Fprintf(&out, "-%d: %s\n", i+1, a[i])
			i++
		default:
			fmt.Fprintf(&out, "+%d: %s\n", j+1, b[j])
			j++
		}
	}
	return out.String()
}

func TestGoldenJSONC(t *testing.T) {
	root, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	seeded := filepath.Join(root, "testdata", "golden", "seeded")
	for _, name := range []string{"seeded-jsonc-claude-settings", "seeded-jsonc-opencode", "seeded-jsonc-project-claude-settings"} {
		t.Run(name, func(t *testing.T) {
			runGoldenJSONC(t, filepath.Join(seeded, name), filepath.Join(seeded, "_blobs"))
		})
	}
}

func runGoldenJSONC(t *testing.T, dir, blobs string) {
	var sc goldenScenario
	b, err := os.ReadFile(filepath.Join(dir, "scenario.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &sc); err != nil {
		t.Fatal(err)
	}
	g := goldenEnv{home: t.TempDir(), project: t.TempDir(), blobs: blobs}
	e := &Engine{
		Paths:   paths.New(map[string]string{"HOME": g.home}, paths.Posix(), func() string { return g.home }),
		Version: "9.9.9",
	}
	n := 0
	e.Now = func() time.Time {
		n++
		return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(n) * time.Second)
	}

	// Seed: only the JSON/JSONC files; the other seed files are not this test's business.
	prevTree := map[string]string{}
	for key, sha := range goldenTree(t, filepath.Join(dir, "00-seed")) {
		p := g.host(key)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(g.blob(t, sha)), 0o644); err != nil {
			t.Fatal(err)
		}
		prevTree[key] = sha
	}

	var prev []map[string]json.RawMessage
	for _, step := range sc.Steps[1:] {
		stepDir := filepath.Join(dir, step)
		cur, ok := goldenRecords(t, stepDir)
		cmdBytes, _ := os.ReadFile(filepath.Join(stepDir, "cmd"))
		cmd := strings.TrimSpace(string(cmdBytes))
		if !ok {
			// No manifest.json: a read-only command (status), so there is nothing to apply.
			t.Logf("%s: skipped, no manifest.json (%s)", step, cmd)
			continue
		}
		t.Run(step, func(t *testing.T) {
			words := strings.Fields(cmd)
			curKeys, prevKeys := map[string]bool{}, map[string]bool{}
			for _, r := range cur {
				curKeys[goldenKey(g, r)] = true
			}
			for _, r := range prev {
				prevKeys[goldenKey(g, r)] = true
			}
			tree := goldenTree(t, stepDir)

			switch {
			case strings.Contains(cmd, " install "):
				item := words[2]
				m, err := manifest.Load(e.Paths.StatePaths().Manifest)
				if err != nil {
					t.Fatal(err)
				}
				byKey := map[string]*manifest.Record{}
				for _, r := range m.Records {
					byKey[manifest.RecordKey(r)] = r
				}
				var plan []Planned
				for _, r := range prev {
					if curKeys[goldenKey(g, r)] || !strings.HasPrefix(rawStr(r, "item"), item+"@") {
						continue
					}
					rec := byKey[goldenKey(g, r)]
					if rec == nil {
						t.Fatalf("no engine record to remove for %s", goldenKey(g, r))
					}
					plan = append(plan, PlanRemoval(rec))
				}
				for _, r := range cur {
					op := manifest.Op{
						Kind:      manifest.Kind(rawStr(r, "kind")),
						Runtime:   tiers.Runtime(rawStr(r, "runtime")),
						Component: rawStr(r, "component"),
						Path:      g.denorm(rawStr(r, "path")),
						Label:     rawStr(r, "label"),
						Item:      g.denorm(rawStr(r, "item")),
					}
					if op.Kind == manifest.KindJSONSet {
						if err := json.Unmarshal(r["pointer"], &op.Pointer); err != nil {
							t.Fatal(err)
						}
						v, err := jsonc.ParseJSON("value", string(r["value"]))
						if err != nil {
							t.Fatal(err)
						}
						op.Value = v
					} else {
						op.Event = rawStr(r, "event")
						op.Command = g.denorm(rawStr(r, "command"))
						sha := tree[pathKey(g, op.Path)]
						op.Matcher = goldenMatcher(t, g.blob(t, sha), op.Event, op.Command)
					}
					planned, err := e.PlanOp(op, byKey[goldenKey(g, r)])
					if err != nil {
						t.Fatal(err)
					}
					plan = append(plan, planned)
				}
				res, err := e.ApplyPlan(plan)
				if err != nil {
					t.Fatal(err)
				}
				if len(res.Errors) > 0 {
					t.Fatalf("apply errors: %+v", res.Errors)
				}
			case strings.Contains(cmd, " uninstall "):
				_, err := e.Uninstall(func(r *manifest.Record) bool {
					k := manifest.RecordKey(r)
					return prevKeys[k] && !curKeys[k]
				}, false)
				if err != nil {
					t.Fatal(err)
				}
			default:
				t.Skipf("command %q is neither install nor uninstall", cmd)
			}

			// Files: bytes, and absence.
			for key := range prevTree {
				if _, still := tree[key]; !still {
					if _, err := os.Stat(g.host(key)); !os.IsNotExist(err) {
						t.Errorf("%s: golden has it removed, it still exists (err %v)", key, err)
					}
				}
			}
			for key, sha := range tree {
				got, err := os.ReadFile(g.host(key))
				if err != nil {
					t.Errorf("%s: %v", key, err)
					continue
				}
				if want := g.blob(t, sha); string(got) != want {
					t.Errorf("%s differs from golden (- golden, + go):\n%s", key, lineDiff(want, string(got)))
				}
			}
			prevTree = tree

			// Records.
			m, err := manifest.Load(e.Paths.StatePaths().Manifest)
			if err != nil {
				t.Fatal(err)
			}
			var gotRecs []*manifest.Record
			for _, r := range m.Records {
				if r.Kind == manifest.KindJSONSet || r.Kind == manifest.KindJSONHook {
					gotRecs = append(gotRecs, r)
				}
			}
			var enc struct {
				Records []map[string]json.RawMessage `json:"records"`
			}
			if err := json.Unmarshal([]byte(manifest.Encode(&manifest.Manifest{Records: gotRecs})), &enc); err != nil {
				t.Fatal(err)
			}
			if len(enc.Records) != len(cur) {
				t.Errorf("json records: go has %d, golden has %d", len(enc.Records), len(cur))
			}
			fields := []string{"kind", "path", "item", "pointer", "value", "prev", "existingDepth", "createdFile", "hookCreated", "event", "command"}
			for i := 0; i < len(cur) && i < len(enc.Records); i++ {
				gotRec := enc.Records[i]
				for _, f := range fields {
					if f == "prev" || f == "value" {
						// Compared as text, so key order and number literals count.
						if w, h := compactRaw(t, cur[i][f]), compactRaw(t, gotRec[f]); w != h {
							t.Errorf("record %d (%s) field %s: golden %s, go %s", i, goldenKey(g, cur[i]), f, w, h)
						}
						continue
					}
					var want, have any
					if raw, ok := cur[i][f]; ok {
						_ = json.Unmarshal(raw, &want)
					}
					if raw, ok := gotRec[f]; ok {
						_ = json.Unmarshal(raw, &have)
					}
					if s, ok := have.(string); ok {
						have = g.norm(s)
					}
					if !reflect.DeepEqual(want, have) {
						t.Errorf("record %d (%s) field %s: golden %v, go %v", i, goldenKey(g, cur[i]), f, want, have)
					}
				}
			}
			prev = cur
		})
	}
}

// compactRaw is a recorded JSON value as compact text; an absent field and null both read "".
func compactRaw(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// pathKey turns a host path back into its HOME/ or PROJECT/ tree key.
func pathKey(g goldenEnv, p string) string {
	// ToSlash is the identity off Windows, where the denormalised path mixes both separators.
	p, home, project := filepath.ToSlash(p), filepath.ToSlash(g.home), filepath.ToSlash(g.project)
	switch {
	case strings.HasPrefix(p, home+"/"):
		return "HOME/" + p[len(home)+1:]
	case strings.HasPrefix(p, project+"/"):
		return "PROJECT/" + p[len(project)+1:]
	}
	return p
}
