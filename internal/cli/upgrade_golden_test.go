package cli

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The TypeScript installs these tests take over are the trees the goldens recorded from the
// TypeScript 0.26 CLI: every base, seeded and hand-off scenario, up to its first uninstall.

const goldenRoot = "../../testdata/golden"

// tsVersion stands in for <VERSION> in a TypeScript tree: a 0.26 release.
const tsVersion = "0.26.0"

var stampRe = regexp.MustCompile(`<STAMP(?:-(\d+))?>`)

// tsHome is a TypeScript install materialised from a golden tree.
type tsHome struct {
	home, project string
}

func (h tsHome) denormalise(s string) string {
	// Forward slashes keep a Windows path valid inside the JSON manifests and settings.
	s = strings.NewReplacer("<HOME>", filepath.ToSlash(h.home), "<PROJECT>", filepath.ToSlash(h.project), "<VERSION>", tsVersion).Replace(s)
	return stampRe.ReplaceAllStringFunc(s, func(tok string) string {
		n := "1"
		if m := stampRe.FindStringSubmatch(tok); m[1] != "" {
			n = m[1]
		}
		return fmt.Sprintf("2000-01-01T00-00-00-%03sZ", n)
	})
}

func (h tsHome) normalise(s string) string {
	return strings.NewReplacer(h.project, "<PROJECT>", h.home, "<HOME>",
		filepath.ToSlash(h.project), "<PROJECT>", filepath.ToSlash(h.home), "<HOME>").Replace(s)
}

// hostPath maps a tree key such as HOME/.claude/settings.json onto the sandbox.
func (h tsHome) hostPath(t *testing.T, key string) string {
	t.Helper()
	key = h.denormalise(key)
	switch {
	case strings.HasPrefix(key, "HOME/"):
		return filepath.Join(h.home, key[len("HOME/"):])
	case strings.HasPrefix(key, "PROJECT/"):
		return filepath.Join(h.project, key[len("PROJECT/"):])
	}
	t.Fatalf("bad tree key %q", key)
	return ""
}

type treeEntry struct {
	kind, mode, sha, target string
}

func parseGoldenTree(t *testing.T, file string) map[string]treeEntry {
	t.Helper()
	out := map[string]treeEntry{}
	for _, line := range strings.Split(readFile(t, file), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		switch {
		case len(f) == 2 && f[1] == "dir":
			out[strings.TrimSuffix(f[0], "/")] = treeEntry{kind: "dir"}
		case len(f) == 3 && f[1] == "symlink":
			out[f[0]] = treeEntry{kind: "symlink", target: f[2]}
		case len(f) == 3:
			out[f[0]] = treeEntry{kind: "file", mode: f[1], sha: f[2]}
		default:
			t.Fatalf("%s: bad line %q", file, line)
		}
	}
	return out
}

// materialise writes a golden tree into the sandbox, files from the group's blobs.
func (h tsHome) materialise(t *testing.T, tree map[string]treeEntry, blobs string) {
	t.Helper()
	keys := make([]string, 0, len(tree))
	for k := range tree {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e, p := tree[k], h.hostPath(t, k)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		switch e.kind {
		case "dir":
			err = os.MkdirAll(p, 0o755)
		case "symlink":
			err = os.Symlink(h.denormalise(e.target), p)
		default:
			mode := os.FileMode(0o644)
			if e.mode == "0755" {
				mode = 0o755
			}
			if err = os.WriteFile(p, []byte(h.denormalise(readFile(t, filepath.Join(blobs, e.sha)))), mode); err == nil {
				err = os.Chmod(p, mode)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// applyEdits applies a step's edits.json like the golden recorder.
func (h tsHome) applyEdits(t *testing.T, stepDir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(stepDir, "edits.json"))
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	var edits []struct {
		Path, Content string
		Append        bool
	}
	if err := json.Unmarshal(data, &edits); err != nil {
		t.Fatal(err)
	}
	for _, e := range edits {
		p, content := h.hostPath(t, e.Path), h.denormalise(e.Content)
		if e.Append {
			f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.WriteString(content)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		writeFile(t, p, content)
	}
}

// agentConfigOwn are agi's own state, configuration and data, which differ by design.
var agentConfigOwn = []string{"HOME/.local/state/agent-config", "HOME/.config/agent-config", "HOME/.local/share/agent-config"}

func ownPath(key string) bool {
	switch key {
	case "HOME/.local", "HOME/.local/state", "HOME/.local/share", "HOME/.config":
		return true
	}
	return slices.ContainsFunc(agentConfigOwn, func(p string) bool { return key == p || strings.HasPrefix(key, p+"/") })
}

// snapshotTree reads the sandbox back in golden form, without agi's own paths.
func (h tsHome) snapshotTree(t *testing.T) map[string]treeEntry {
	t.Helper()
	out := map[string]treeEntry{}
	for _, root := range []struct{ prefix, dir string }{{"HOME", h.home}, {"PROJECT", h.project}} {
		err := filepath.WalkDir(root.dir, func(p string, d os.DirEntry, err error) error {
			if err != nil || p == root.dir {
				return err
			}
			rel, _ := filepath.Rel(root.dir, p)
			key := root.prefix + "/" + filepath.ToSlash(rel)
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				target, err := os.Readlink(p)
				if err != nil {
					return err
				}
				out[key] = treeEntry{kind: "symlink", target: h.normalise(target)}
			case info.IsDir():
				out[key] = treeEntry{kind: "dir"}
			default:
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				sum := sha256.Sum256([]byte(h.normalise(string(data))))
				out[key] = treeEntry{kind: "file", mode: fmt.Sprintf("%04o", info.Mode().Perm()), sha: hex.EncodeToString(sum[:])}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for k := range out {
		if ownPath(k) {
			delete(out, k)
		}
	}
	return out
}

// emptyDir reports whether key is a folder with nothing in it in tree. TypeScript leaves the
// hooks folder empty when the item whose script created it goes before another item's
// script; after the take-over that folder is pruned with the last script, so it may be missing.
func emptyDir(tree map[string]treeEntry, key string) bool {
	if tree[key].kind != "dir" {
		return false
	}
	for k := range tree {
		if strings.HasPrefix(k, key+"/") && tree[k].kind != "dir" {
			return false
		}
	}
	return true
}

func diffTrees(want, got map[string]treeEntry) []string {
	var out []string
	for k, w := range want {
		if ownPath(k) {
			continue
		}
		if g, ok := got[k]; !ok {
			if !emptyDir(want, k) {
				out = append(out, "missing "+k)
			}
		} else if g != w {
			out = append(out, fmt.Sprintf("differs %s: want %+v, got %+v", k, w, g))
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			out = append(out, "extra "+k)
		}
	}
	sort.Strings(out)
	return out
}

// goldenCase is one scenario: the TypeScript state to take over and the uninstall to compare.
type goldenCase struct {
	name, blobs string
	// state is the tree of the last step before the uninstall, edits are the steps whose
	// edits.json apply on top of it.
	state string
	edits []string
	// uninstalls are the uninstall steps TypeScript recorded next (cmd, exit code, tree), in
	// order; none means uninstall everything and expect the seed.
	uninstalls []string
	seed       []string
	seedTree   string
}

func goldenCases(t *testing.T) []goldenCase {
	t.Helper()
	var out []goldenCase
	// Absolute, since each case changes into its project directory.
	goldenRoot, err := filepath.Abs(goldenRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range []string{"base", "seeded", "handoff"} {
		dirs, err := os.ReadDir(filepath.Join(goldenRoot, group))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range dirs {
			if !d.IsDir() || strings.HasPrefix(d.Name(), "_") {
				continue
			}
			dir := filepath.Join(goldenRoot, group, d.Name())
			var sc struct {
				Seed  []string `json:"seed"`
				Steps []string `json:"steps"`
			}
			if err := json.Unmarshal([]byte(readFile(t, filepath.Join(dir, "scenario.json"))), &sc); err != nil {
				t.Fatal(err)
			}
			c := goldenCase{name: group + "/" + d.Name(), blobs: filepath.Join(goldenRoot, group, "_blobs"), seed: sc.Seed}
			if len(sc.Seed) > 0 {
				c.seedTree = filepath.Join(dir, "00-seed", "tree.txt")
			}
			if len(sc.Steps) == 0 { // base scenarios have fixed steps, in name order
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatal(err)
				}
				for _, e := range entries {
					if e.IsDir() {
						sc.Steps = append(sc.Steps, e.Name())
					}
				}
			}
			for _, step := range sc.Steps {
				sd := filepath.Join(dir, step)
				cmd, _ := os.ReadFile(filepath.Join(sd, "cmd"))
				hasTree := exists(filepath.Join(sd, "tree.txt"))
				uninstall := strings.Contains(string(cmd), " uninstall") && hasTree
				if len(c.uninstalls) > 0 {
					if uninstall {
						c.uninstalls = append(c.uninstalls, sd)
					} else if hasTree || exists(filepath.Join(sd, "edits.json")) {
						break // a later install: the comparison ends here
					}
					continue
				}
				if uninstall {
					c.uninstalls = append(c.uninstalls, sd)
					continue
				}
				if exists(filepath.Join(sd, "edits.json")) {
					c.edits = append(c.edits, sd)
				}
				if hasTree && len(cmd) > 0 && step != "00-seed" {
					c.state, c.edits = sd, nil
				}
			}
			if c.state != "" {
				out = append(out, c)
			}
		}
	}
	return out
}

// seedEntries is the tree from before the TypeScript install: the seed files and their folders.
func (c goldenCase) seedEntries(t *testing.T) map[string]treeEntry {
	t.Helper()
	want := map[string]treeEntry{}
	if c.seedTree == "" {
		return want
	}
	seed := parseGoldenTree(t, c.seedTree)
	for _, k := range c.seed {
		want[k] = seed[k]
		for dir := filepath.Dir(k); strings.Contains(dir, "/"); dir = filepath.Dir(dir) {
			want[dir] = treeEntry{kind: "dir"}
		}
	}
	return want
}

// hasTSHookFiles reports whether a tree still holds TypeScript hook scripts.
func hasTSHookFiles(tree map[string]treeEntry) bool {
	for k := range tree {
		if strings.HasSuffix(k, ".mjs") || strings.HasSuffix(k, "/statusline.sh") {
			return true
		}
	}
	return false
}

// TestFinishUpgradeGoldens takes over every recorded TypeScript install: finish-upgrade
// succeeds, a re-apply then changes nothing, doctor and the start-up notice no longer see
// TypeScript, a second finish-upgrade changes nothing, and the uninstall the TypeScript CLI
// recorded next leaves the same files it left (pre-TypeScript files restored, user edits kept).
func TestFinishUpgradeGoldens(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("take-over re-plans every entry as create on Windows because the Linux-recorded TypeScript manifests hold '/' paths that do not match native C:\\... entries; the backup layout is also <STAMP>/C/Users/... (the test's mkdir <STAMP> + C: fails) (RIG-113)")
	}
	cases := goldenCases(t)
	if len(cases) < 50 {
		t.Fatalf("only %d golden cases found", len(cases))
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := tsHome{home: sandbox(t), project: t.TempDir()}
			t.Chdir(h.project)
			h.materialise(t, parseGoldenTree(t, filepath.Join(c.state, "tree.txt")), c.blobs)
			for _, e := range c.edits {
				h.applyEdits(t, e)
			}

			if _, errs := runWant(t, ExitOK, "status"); !strings.Contains(errs, "run `agi finish-upgrade`") {
				// The TypeScript CLI installed nothing here (an item with nothing for the runtime).
				if out, errs := runWant(t, ExitOK, "finish-upgrade", "--yes"); !strings.HasPrefix(out, "Nothing to take over") || errs != "" {
					t.Errorf("finish-upgrade without a TypeScript install:\n%s%s", out, errs)
				}
				return
			}
			out, errs := runWant(t, ExitOK, "finish-upgrade", "--yes")
			if errs != "" {
				t.Fatalf("finish-upgrade stderr:\n%s\nstdout:\n%s", errs, out)
			}
			// A re-apply changes nothing but the files the user edited, which the take-over kept.
			out, _ = runWant(t, ExitOK, "install", "--dry-run", "--json")
			var doc planDoc
			if err := json.Unmarshal([]byte(out), &doc); err != nil {
				t.Fatal(err)
			}
			for _, p := range doc.Plan {
				if p.Action != "unchanged" && p.Action != "skip" && !strings.HasPrefix(p.Reason, "edited since install") {
					t.Errorf("re-apply after the take-over: %s %s %s (%s)", p.Action, p.Label, p.Path, p.Reason)
				}
			}
			code, out, errs := run("doctor")
			if strings.Contains(out+errs, "typescript install") || strings.Contains(errs, "notice") {
				t.Errorf("doctor still sees TypeScript (exit %d):\n%s%s", code, out, errs)
			}
			after := h.snapshotTree(t)
			if out, errs := runWant(t, ExitOK, "finish-upgrade", "--yes"); !strings.HasPrefix(out, "Nothing to take over") || errs != "" {
				t.Errorf("second finish-upgrade:\n%s%s", out, errs)
			}
			if d := diffTrees(after, h.snapshotTree(t)); len(d) > 0 {
				t.Errorf("second finish-upgrade changed files:\n%s", strings.Join(d, "\n"))
			}

			// The uninstalls TypeScript recorded next, each compared with its tree. While other
			// items remain, TypeScript still runs their hooks from .mjs files and agi from the
			// shim, so such a tree is not compared; everything is then uninstalled and compared
			// with the files from before the TypeScript install.
			lastCode, partial := ExitOK, true
			for _, u := range c.uninstalls {
				h.applyEdits(t, u)
				args := strings.Fields(h.denormalise(strings.TrimSpace(readFile(t, filepath.Join(u, "cmd")))))[1:]
				if _, err := fmt.Sscan(readFile(t, filepath.Join(u, "exit_code")), &lastCode); err != nil {
					t.Fatal(err)
				}
				runWant(t, lastCode, args...)
				want := parseGoldenTree(t, filepath.Join(u, "tree.txt"))
				if partial = hasTSHookFiles(want); partial {
					continue
				}
				if d := diffTrees(want, h.snapshotTree(t)); len(d) > 0 {
					t.Errorf("%s after the take-over differs from TypeScript's:\n%s", filepath.Base(u), strings.Join(d, "\n"))
				}
			}
			if !partial || lastCode != ExitOK {
				return
			}
			runWant(t, ExitOK, "uninstall", "--yes")
			if d := diffTrees(c.seedEntries(t), h.snapshotTree(t)); len(d) > 0 {
				t.Errorf("full uninstall after the take-over differs from before the TypeScript install:\n%s", strings.Join(d, "\n"))
			}
		})
	}
}
