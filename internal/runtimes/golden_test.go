package runtimes_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/paths"
	_ "github.com/elvisgastelum/agent-config/internal/runtimes"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

const ladderKey = "model-ladder@user"

// skipKeys are tree entries whose parity is the CLI replay's job, not this test's.
var skipKeys = map[string]bool{
	"HOME/.config/agent-config/config.json":        true,
	"HOME/.local/state/agent-config/manifest.json": true,
}

// goldenEntry is one line of a recorded tree.txt, with the normalised content of a file.
type goldenEntry struct {
	kind, mode, text string
}

type sandbox struct {
	t             *testing.T
	root, home    string
	project       string
	scenario      string
	goldenBase    string
	differences   []golden.Entry
	norm          *golden.Normalizer
	denormaliseFn *strings.Replacer
}

func (s *sandbox) denormalise(text string) string { return s.denormaliseFn.Replace(text) }

func (s *sandbox) blob(sha string) string {
	s.t.Helper()
	data, err := os.ReadFile(filepath.Join(s.goldenBase, "_blobs", sha))
	if err != nil {
		s.t.Fatalf("blob %s: %v", sha, err)
	}
	return string(data)
}

// readTree parses a recorded tree.txt into its entries by key.
func (s *sandbox) readTree(file string) map[string]goldenEntry {
	s.t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		s.t.Fatal(err)
	}
	out := map[string]goldenEntry{}
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		switch {
		case len(f) == 2 && f[1] == "dir":
			out[strings.TrimSuffix(f[0], "/")] = goldenEntry{kind: "dir"}
		case len(f) == 3 && f[1] == "symlink":
			out[f[0]] = goldenEntry{kind: "symlink", text: f[2]}
		case len(f) == 3:
			out[f[0]] = goldenEntry{kind: "file", mode: f[1], text: s.blob(f[2])}
		default:
			s.t.Fatalf("%s: malformed tree line %q", file, line)
		}
	}
	return out
}

// seed writes every entry of the scenario's 00-seed tree into the sandbox.
func (s *sandbox) seed(dir string) {
	s.t.Helper()
	file := filepath.Join(dir, "00-seed", "tree.txt")
	if _, err := os.Stat(file); err != nil {
		return
	}
	entries := s.readTree(file)
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		e := entries[key]
		host := s.hostPath(s.denormalise(key))
		if e.kind == "dir" {
			must(s.t, os.MkdirAll(host, 0o755))
			continue
		}
		mode := fs.FileMode(0o644)
		if e.mode == "0755" {
			mode = 0o755
		}
		must(s.t, os.MkdirAll(filepath.Dir(host), 0o755))
		must(s.t, os.WriteFile(host, []byte(s.denormalise(e.text)), mode))
		must(s.t, os.Chmod(host, mode))
	}
}

// hostPath maps a "<HOME>/rel" key, already denormalised, back to itself; a tree key such as
// "HOME/rel" maps to the sandbox path.
func (s *sandbox) hostPath(key string) string {
	switch {
	case strings.HasPrefix(key, "HOME/"):
		return filepath.Join(s.home, filepath.FromSlash(key[len("HOME/"):]))
	case strings.HasPrefix(key, "PROJECT/"):
		return filepath.Join(s.project, filepath.FromSlash(key[len("PROJECT/"):]))
	}
	s.t.Fatalf("bad tree path %q", key)
	return ""
}

// backupAncestor reports whether rel (relative to HOME) is a directory inside a backup stamp
// that mirrors the sandbox root or one of its ancestors, such as backups/<stamp>/tmp. These
// differ per machine; the golden recorder leaves them out.
func (s *sandbox) backupAncestor(rel string) bool {
	rest, ok := strings.CutPrefix(rel, ".local/state/agent-config/backups/")
	if !ok {
		return false
	}
	_, mirrored, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	roots := []string{s.root}
	if real, err := filepath.EvalSymlinks(s.root); err == nil {
		roots = append(roots, real)
	}
	for _, root := range roots {
		root = strings.TrimPrefix(filepath.ToSlash(root), "/")
		if root == mirrored || strings.HasPrefix(root, mirrored+"/") {
			return true
		}
	}
	return false
}

type snapEntry struct {
	key, kind, mode, raw string
}

// snapshot lists the sandbox home tree, like the recorder.
func (s *sandbox) snapshot() []snapEntry {
	s.t.Helper()
	var out []snapEntry
	err := filepath.WalkDir(s.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil || p == s.home {
			return err
		}
		rel, err := filepath.Rel(s.home, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		e := snapEntry{key: "HOME/" + rel}
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			e.kind = "symlink"
			if e.raw, err = os.Readlink(p); err != nil {
				return err
			}
		case info.IsDir():
			if s.backupAncestor(rel) {
				return nil
			}
			e.kind = "dir"
		default:
			e.kind, e.mode = "file", "0644"
			if info.Mode().Perm()&0o100 != 0 {
				e.mode = "0755"
			}
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			e.raw = string(data)
		}
		out = append(out, e)
		return nil
	})
	must(s.t, err)
	return out
}

// listed is the difference entry that explains key, nil when none does.
func (s *sandbox) listed(step, key string) *golden.Entry {
	full := s.scenario + "/" + step + "/" + key
	for i := range s.differences {
		if golden.MatchPath(s.differences[i].Path, full) {
			return &s.differences[i]
		}
	}
	return nil
}

// compare checks the sandbox home against the recorded tree of a step.
func (s *sandbox) compare(step, treeFile string) {
	s.t.Helper()
	want := s.readTree(treeFile)
	snap := s.snapshot()
	texts := make([]string, 0, len(snap)*2)
	for _, e := range snap {
		texts = append(texts, e.key, e.raw)
	}
	s.norm.LearnStamps(texts...)
	for _, e := range snap {
		if e.kind == "file" {
			s.norm.Learn([]byte(e.raw))
		}
	}
	got := map[string]goldenEntry{}
	for _, e := range snap {
		entry := goldenEntry{kind: e.kind, mode: e.mode}
		switch e.kind {
		case "file":
			entry.text = s.norm.Text(e.raw)
		case "symlink":
			entry.text = s.norm.Text(e.raw)
		}
		got[s.norm.Text(e.key)] = entry
	}
	keys := map[string]bool{}
	for k := range want {
		keys[k] = true
	}
	for k := range got {
		keys[k] = true
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		if !skipKeys[k] {
			sorted = append(sorted, k)
		}
	}
	sort.Strings(sorted)
	for _, k := range sorted {
		w, inWant := want[k]
		g, inGot := got[k]
		if s.listed(step, k) != nil {
			continue
		}
		name := s.scenario + "/" + step + "/" + k
		switch {
		case inWant && !inGot:
			s.t.Errorf("%s: missing (golden %s)", name, w.kind)
		case !inWant && inGot:
			s.t.Errorf("%s: extra (%s)", name, g.kind)
		case w != g:
			s.t.Errorf("%s: differs (golden %s %s, go %s %s)\n%s", name, w.kind, w.mode, g.kind, g.mode,
				golden.UnifiedDiff("golden/"+name, "go/"+name, w.text, g.text))
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// claudeSelected reports whether the user-scope ladder entry installs for claude.
func claudeSelected(cfg config.Config) bool {
	for _, e := range cfg.Catalog {
		if e.Item == config.LadderItem && e.Project == "" && slices.Contains(e.Runtimes, tiers.Claude) {
			return true
		}
	}
	return false
}

type hookSpec struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	OnFail  string   `json:"onFailure"`
}

type matcherGroup struct {
	Matcher string     `json:"matcher"`
	Hooks   []hookSpec `json:"hooks"`
}

type claudeSettings struct {
	Hooks struct {
		PreToolUse []matcherGroup `json:"PreToolUse"`
	} `json:"hooks"`
	Env map[string]json.RawMessage `json:"env"`
}

// readSettings parses HOME/.claude/settings.json; ok is false when the file is absent.
func (s *sandbox) readSettings() (claudeSettings, bool) {
	s.t.Helper()
	var out claudeSettings
	data, err := os.ReadFile(filepath.Join(s.home, ".claude", "settings.json"))
	if os.IsNotExist(err) {
		return out, false
	}
	must(s.t, err)
	must(s.t, json.Unmarshal(data, &out))
	return out, true
}

// checkClaudeHook asserts the read-guard hook entry and the shim after apply.
func (s *sandbox) checkClaudeHook(p paths.Paths, cfg config.Config) {
	s.t.Helper()
	shim := hookcmd.ShimPath(p)
	settings, ok := s.readSettings()
	// Any group on the read-guard matcher or naming read-guard counts, so a regressed entry
	// with another command is still found.
	var guards []matcherGroup
	for _, g := range settings.Hooks.PreToolUse {
		named := g.Matcher == "Read|Bash"
		for _, h := range g.Hooks {
			if strings.Contains(h.Command, "read-guard") || slices.Contains(h.Args, "read-guard") {
				named = true
			}
		}
		if named {
			guards = append(guards, g)
		}
	}
	if !slices.Contains(cfg.Components, "read-guard") {
		if ok && len(guards) > 0 {
			s.t.Errorf("settings.json has a read-guard entry without the read-guard component")
		}
		return
	}
	if len(guards) != 1 || len(guards[0].Hooks) != 1 {
		s.t.Fatalf("settings.json read-guard groups = %+v, want exactly one with one hook (file present: %v)", guards, ok)
	}
	h := guards[0].Hooks[0]
	if h.Command != shim {
		s.t.Errorf("hook command = %q, want the shim %q", h.Command, shim)
	}
	if h.Type != "command" {
		s.t.Errorf("hook type = %q, want command", h.Type)
	}
	if !slices.Equal(h.Args, []string{"hook", "read-guard"}) {
		s.t.Errorf("hook args = %q, want [hook read-guard]", h.Args)
	}
	if h.OnFail != "block" {
		s.t.Errorf("hook onFailure = %q, want block", h.OnFail)
	}
	var lines string
	if err := json.Unmarshal(settings.Env["AGENT_CONFIG_MIN_LINES"], &lines); err != nil {
		s.t.Errorf("env.AGENT_CONFIG_MIN_LINES is not a JSON string: %v", err)
	} else if lines != strconv.Itoa(cfg.MinLines) {
		s.t.Errorf("env.AGENT_CONFIG_MIN_LINES = %q, want %q", lines, strconv.Itoa(cfg.MinLines))
	}
	if runtime.GOOS == "windows" {
		// hookcmd.ShimOp returns ErrWindowsShim on Windows: apply never writes the launcher at
		// hookcmd.ShimPath (<data dir>/bin/agi.exe). It is the .exe from the release zip, installed by the
		// Windows install channels, so nothing exists there in this test and the existence check is skipped.
		s.t.Logf("shim existence not checked on Windows: apply does not write the launcher %s (shipped in the release zip)", shim)
		return
	}
	info, err := os.Stat(shim)
	if err != nil {
		s.t.Errorf("shim: %v", err)
	} else if info.Mode().Perm() != 0o755 {
		s.t.Errorf("shim mode = %v, want 0755", info.Mode().Perm())
	}
}

// checkClaudeUninstall asserts settings.json matches the golden tree and the shim is gone.
// It deliberately ignores the hooks.yaml exemption for settings.json: that glob covers every
// step, but once the hook entry is removed Go and TypeScript write the same file.
func (s *sandbox) checkClaudeUninstall(p paths.Paths, treeFile string) {
	s.t.Helper()
	const key = "HOME/.claude/settings.json"
	want, listed := s.readTree(treeFile)[key]
	data, err := os.ReadFile(s.hostPath(key))
	switch {
	case listed && err != nil:
		s.t.Errorf("settings.json missing after uninstall: %v", err)
	case listed:
		s.norm.Learn(data)
		if got := s.norm.Text(string(data)); got != want.text {
			s.t.Errorf("settings.json differs after uninstall\n%s", golden.UnifiedDiff("golden/"+key, "go/"+key, want.text, got))
		}
	case err == nil:
		s.t.Errorf("settings.json present after uninstall, golden has none")
	case !os.IsNotExist(err):
		s.t.Errorf("settings.json: %v", err)
	}
	if _, err := os.Stat(hookcmd.ShimPath(p)); !os.IsNotExist(err) {
		s.t.Errorf("shim still present after uninstall (stat err: %v)", err)
	}
}

func TestLadderGoldens(t *testing.T) {
	repo, err := golden.RepoRoot()
	must(t, err)
	base := filepath.Join(repo, "testdata", "golden", "base")
	dirs, err := filepath.Glob(filepath.Join(base, "model-ladder-user-*"))
	must(t, err)
	if len(dirs) == 0 {
		t.Fatal("no model-ladder-user-* goldens found")
	}
	differences, err := golden.LoadDifferences(filepath.Join(repo, "testdata", "differences"))
	must(t, err)
	for _, dir := range dirs {
		name := filepath.Base(dir)
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" && name == "model-ladder-user-claude-existing" {
				t.Skip("Windows backs a file up under <STAMP>/C/Users/... (manifest.BackupRel puts the drive letter first), while the golden holds <STAMP>/<HOME>/...; the Linux golden tree cannot be compared")
			}
			root := t.TempDir()
			s := &sandbox{
				t: t, root: root, home: filepath.Join(root, "home"), project: filepath.Join(root, "project"),
				scenario: name, goldenBase: base, differences: differences,
				norm: golden.NewNormalizer(root, "", "", "", ""),
			}
			s.denormaliseFn = strings.NewReplacer("<HOME>", s.home, "<PROJECT>", s.project, "<TMP>", s.root)
			must(t, os.Mkdir(s.home, 0o755))
			must(t, os.Mkdir(s.project, 0o755))
			s.seed(dir)

			home := s.home
			p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
			a := app.New(p)
			a.Engine.Version = "9.9.9"
			n := 0
			a.Engine.Now = func() time.Time {
				n++
				return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(n) * time.Second)
			}
			a.Cwd = s.project

			cfgJSON, err := os.ReadFile(filepath.Join(dir, "01-apply", "config.json"))
			must(t, err)
			must(t, os.MkdirAll(filepath.Dir(p.ConfigPath()), 0o755))
			must(t, os.WriteFile(p.ConfigPath(), []byte(s.denormalise(string(cfgJSON))), 0o644))
			cfg, err := a.LoadConfig()
			must(t, err)

			plan, err := a.BuildPlan(cfg, []string{ladderKey})
			must(t, err)
			res, err := a.Apply(cfg, plan)
			must(t, err)
			for _, e := range res.Errors {
				t.Errorf("apply: %v", e)
			}
			s.compare("01-apply", filepath.Join(dir, "01-apply", "tree.txt"))
			claude := claudeSelected(cfg)
			if claude {
				s.checkClaudeHook(p, cfg)
			}

			again, err := a.BuildPlan(cfg, []string{ladderKey})
			must(t, err)
			if len(again.Changes()) != 0 {
				t.Errorf("reapply plans %d change(s), first: %+v", len(again.Changes()), again.Changes()[0].Op.Path)
			}
			_, err = a.Apply(cfg, again)
			must(t, err)

			out, err := a.UninstallSelection(app.Selection{Key: ladderKey}, false)
			must(t, err)
			if len(out.Kept()) != 0 {
				t.Errorf("uninstall kept %d file(s)", len(out.Kept()))
			}
			s.compare("08-uninstall", filepath.Join(dir, "08-uninstall", "tree.txt"))
			if claude {
				s.checkClaudeUninstall(p, filepath.Join(dir, "08-uninstall", "tree.txt"))
			}
		})
	}
}
