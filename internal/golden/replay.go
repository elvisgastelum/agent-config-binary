// Package golden replays the goldens recorded by tools/golden against the Go
// CLI and reports every difference, so parity is proven file by file.
package golden

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// Env is the isolated environment of one replayed CLI session.
type Env struct {
	// Root is the sandbox root holding Home, Project and Bin.
	Root string
	// Home is the sandbox HOME directory.
	Home string
	// Project is the sandbox project directory and the working directory of the command.
	Project string
	// Bin is the sandbox PATH directory.
	Bin string
}

// Vars returns the environment variables the recorder gave the TypeScript CLI. On Windows it
// adds USERPROFILE (agi reads it and ignores HOME there) and, when the host has one, SystemRoot,
// which Windows processes need to start.
func (e Env) Vars() []string {
	vars := []string{"PATH=" + e.Bin, "HOME=" + e.Home, "NO_COLOR=1", "TZ=UTC", "LC_ALL=C"}
	if runtime.GOOS == "windows" {
		vars = append(vars, "USERPROFILE="+e.Home)
		if sr := paths.FromOS().Var("SystemRoot"); sr != "" {
			vars = append(vars, "SystemRoot="+sr)
		}
	}
	return vars
}

// Result is the observable outcome of one CLI invocation.
type Result struct {
	Stdout, Stderr string
	ExitCode       int
}

// RunFunc runs the CLI in env. args exclude the leading "agent-config".
type RunFunc func(env Env, args []string) (Result, error)

// Options configures a replay.
type Options struct {
	// GoldenDir is the recorded golden tree. Default <repo>/testdata/golden/base.
	GoldenDir string
	// DifferencesDir holds the *.yaml lists of known differences. Default <repo>/testdata/differences.
	DifferencesDir string
	// SeedDir, when non-empty, is the golden group whose <scenario>/00-seed/tree.txt and _blobs
	// seed the sandbox instead of GoldenDir's. The seed is input: the Windows goldens record the
	// seed as Windows sees it (backslash link targets), so they are seeded from the base group.
	SeedDir string
	// Differences, when non-nil, is used instead of loading DifferencesDir (an empty non-nil
	// slice means no known differences).
	Differences []Entry
	// Scenario is the scenario directory name to replay.
	Scenario string
	// Run executes the CLI under test.
	Run RunFunc
	// Version is the Go CLI version for the <VERSION> rule; "" disables it.
	Version string
	// Record, when non-empty, makes Replay also write what the CLI under test produced into
	// Record in the golden layout, for review; it never changes the comparison.
	Record string
	// Canonical, when non-nil, rewrites the text of both the golden and the produced item named
	// key (stdout, manifest.json, HOME/<rel>, ...) before they are compared, after Record. The
	// Windows cross-check uses it to set path separators aside, so its differences list holds
	// only what is left.
	Canonical func(key, text string) string
}

// Difference is one place where Go output deviates from the golden.
type Difference struct {
	// Key is "<scenario>/<step>/<file>" or "<scenario>/<step>/<HOME|PROJECT>/<rel>".
	Key string
	// Kind is "differs", "missing" (in golden, not produced) or "extra" (produced, not in golden).
	Kind string
	// Diff is a unified diff from golden to Go, "" when the entry is not text.
	Diff string
	// Golden and Produced are the compared texts of a text entry ("" on the side that is absent), "" when the entry is not text.
	Golden, Produced string
	// Note describes non-text deviations such as kind, mode or symlink target.
	Note string
	// Entry is the listed entry that explains the difference, nil when unlisted.
	Entry *Entry
}

// Report is the outcome of replaying one scenario.
type Report struct {
	// Scenario is the replayed scenario name.
	Scenario string
	// Differences lists every deviation, listed or not, sorted by key.
	Differences []Difference
	// Stale lists in-scope entries that matched no difference.
	Stale []Entry
}

// RepoRoot walks up from the working directory to the directory holding go.mod.
func RepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the working directory")
		}
		dir = parent
	}
}

// Unlisted returns the differences no entry explains.
func (r *Report) Unlisted() []Difference {
	var out []Difference
	for _, d := range r.Differences {
		if d.Entry == nil {
			out = append(out, d)
		}
	}
	return out
}

// Err is nil when every difference is listed and no entry is stale.
func (r *Report) Err() error {
	if len(r.Unlisted()) == 0 && len(r.Stale) == 0 {
		return nil
	}
	return errors.New(r.String())
}

// String renders unlisted differences with their diffs, listed ones on one line each, and stale entries.
func (r *Report) String() string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "scenario %s: %d unlisted difference(s), %d stale entr(ies)\n", r.Scenario, len(r.Unlisted()), len(r.Stale))
	for _, d := range r.Differences {
		if d.Entry != nil {
			continue
		}
		fmt.Fprintf(&sb, "unlisted: %s (%s)", d.Key, d.Kind)
		if d.Note != "" {
			fmt.Fprintf(&sb, " %s", d.Note)
		}
		sb.WriteString("\n")
		sb.WriteString(d.Diff)
	}
	for _, d := range r.Differences {
		if d.Entry != nil {
			fmt.Fprintf(&sb, "listed: %s (%s): %s [decision: %s]\n", d.Key, d.Kind, d.Entry.Reason, d.Entry.Decision)
		}
	}
	for _, e := range r.Stale {
		fmt.Fprintf(&sb, "stale: %s: path %q matched no difference [decision: %s]; delete it\n", e.File, e.Path, e.Decision)
	}
	return sb.String()
}

// Check replays opts.Scenario and fails t on setup errors, unlisted differences and stale entries.
func Check(t testing.TB, opts Options) {
	t.Helper()
	report, err := Replay(opts)
	if err != nil {
		t.Fatal(err)
	}
	if report.Err() != nil {
		t.Error(report.String())
		return
	}
	for _, d := range report.Differences {
		t.Logf("listed difference %s (%s): %s [decision: %s]", d.Key, d.Kind, d.Entry.Reason, d.Entry.Decision)
	}
}

type scenarioFile struct {
	Name string   `json:"name"`
	Seed []string `json:"seed"`
}

func loadScenario(dir string) (scenarioFile, error) {
	var sc scenarioFile
	data, err := os.ReadFile(filepath.Join(dir, "scenario.json"))
	if err != nil {
		return sc, err
	}
	if err := json.Unmarshal(data, &sc); err != nil {
		return sc, fmt.Errorf("%s: %w", filepath.Join(dir, "scenario.json"), err)
	}
	return sc, nil
}

// treeLine is one parsed tree.txt line.
type treeLine struct {
	path   string // without trailing slash
	kind   string // dir, file, symlink
	mode   string // 0644 or 0755 for files
	sha    string // blob name for files
	target string // symlink target
}

func parseTree(text string) ([]treeLine, error) {
	var out []treeLine
	for n, line := range strings.Split(text, "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		bad := fmt.Errorf("tree line %d: malformed %q", n+1, line)
		switch {
		case len(f) == 2 && f[1] == "dir" && strings.HasSuffix(f[0], "/"):
			out = append(out, treeLine{path: strings.TrimSuffix(f[0], "/"), kind: "dir"})
		case len(f) == 3 && f[1] == "symlink":
			out = append(out, treeLine{path: f[0], kind: "symlink", target: f[2]})
		case len(f) == 3 && (f[1] == "0644" || f[1] == "0755"):
			out = append(out, treeLine{path: f[0], kind: "file", mode: f[1], sha: f[2]})
		default:
			return nil, bad
		}
	}
	return out, nil
}

// item is one comparable thing: a text file, or a tree entry.
type item struct {
	kind   string // text, dir, file, symlink
	mode   string
	target string
	text   string
}

func (i item) hasText() bool { return i.kind == "text" || i.kind == "file" }

func (i item) describe() string {
	switch i.kind {
	case "symlink":
		return "symlink -> " + i.target
	case "file":
		return "file " + i.mode
	}
	return i.kind
}

type replayer struct {
	opts  Options
	scDir string
	blobs string
	// seedScDir and seedBlobs hold the seed tree and its blobs (Options.SeedDir, else GoldenDir).
	seedScDir string
	seedBlobs string
	env       Env
	norm      *Normalizer
	paths     *strings.Replacer
}

// Replay runs one golden scenario through opts.Run and reports every difference.
// The error is for setup problems only: a bad golden, bad differences list, a Run failure
// or a sandbox that could not be removed.
func Replay(opts Options) (report *Report, err error) {
	if opts.Scenario == "" || opts.Run == nil {
		return nil, errors.New("golden: Scenario and Run are required")
	}
	if opts.GoldenDir == "" || opts.DifferencesDir == "" {
		repo, err := RepoRoot()
		if err != nil {
			return nil, err
		}
		if opts.GoldenDir == "" {
			opts.GoldenDir = filepath.Join(repo, "testdata", "golden", "base")
		}
		if opts.DifferencesDir == "" {
			opts.DifferencesDir = filepath.Join(repo, "testdata", "differences")
		}
	}
	entries := opts.Differences
	if entries == nil {
		var err error
		if entries, err = LoadDifferences(opts.DifferencesDir); err != nil {
			return nil, err
		}
	}
	scDir := filepath.Join(opts.GoldenDir, opts.Scenario)
	sc, err := loadScenario(scDir)
	if err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp("", "agi-replay-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		if rmErr := removeSandbox(root); rmErr != nil && err == nil {
			report, err = nil, fmt.Errorf("remove replay sandbox: %w", rmErr)
		}
	}()
	env := Env{Root: root, Home: filepath.Join(root, "home"), Project: filepath.Join(root, "project"), Bin: filepath.Join(root, "bin")}
	for _, d := range []string{env.Home, env.Project, env.Bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			return nil, err
		}
	}
	r := &replayer{
		opts:      opts,
		scDir:     scDir,
		blobs:     filepath.Join(opts.GoldenDir, "_blobs"),
		seedScDir: scDir,
		seedBlobs: filepath.Join(opts.GoldenDir, "_blobs"),
		env:       env,
		norm:      NewNormalizer(root, "", "", opts.Version, ""),
		paths:     denormalizer(env),
	}
	if opts.SeedDir != "" {
		r.seedScDir = filepath.Join(opts.SeedDir, opts.Scenario)
		r.seedBlobs = filepath.Join(opts.SeedDir, "_blobs")
	}
	if opts.Record != "" {
		data, err := os.ReadFile(filepath.Join(scDir, "scenario.json"))
		if err != nil {
			return nil, err
		}
		if err := writeRecord(filepath.Join(opts.Record, opts.Scenario, "scenario.json"), data); err != nil {
			return nil, err
		}
	}
	if err := r.materialiseSeed(sc.Seed); err != nil {
		return nil, err
	}
	dirs, err := os.ReadDir(scDir)
	if err != nil {
		return nil, err
	}
	var diffs []Difference
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		got, err := r.replayStep(d.Name())
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", opts.Scenario, d.Name(), err)
		}
		diffs = append(diffs, got...)
	}
	return buildReport(opts.Scenario, diffs, entries), nil
}

// stampTokenRe matches <STAMP> and <STAMP-N>; group 1 is N.
var stampTokenRe = regexp.MustCompile(`<STAMP(?:-(\d+))?>`)

// denormalise turns recorded text back into sandbox text: the path tokens become the sandbox
// paths, and each <STAMP> / <STAMP-N> becomes the real stamp the normaliser learned for it.
// A token nothing registered (a seed stamp) becomes a synthetic stamp that is distinct per
// token and ascending in N: 2000-01-01T00-00-00-001Z for <STAMP>, ...-002Z for <STAMP-2>.
// A token numbered above 999 is left as it is.
func (r *replayer) denormalise(s string) string {
	s = r.paths.Replace(s)
	return stampTokenRe.ReplaceAllStringFunc(s, func(tok string) string {
		if real, ok := r.norm.StampFor(tok); ok {
			return real
		}
		n := 1
		if m := stampTokenRe.FindStringSubmatch(tok); m[1] != "" {
			var err error
			if n, err = strconv.Atoi(m[1]); err != nil {
				return tok
			}
		}
		if n < 1 || n > 999 {
			return tok
		}
		return fmt.Sprintf("2000-01-01T00-00-00-%03dZ", n)
	})
}

func denormalizer(env Env) *strings.Replacer {
	return strings.NewReplacer("<HOME>", env.Home, "<PROJECT>", env.Project, "<BIN>", env.Bin, "<TMP>", env.Root)
}

// buildReport matches differences to in-scope entries; the first matching entry wins.
func buildReport(scenario string, diffs []Difference, entries []Entry) *Report {
	rep := &Report{Scenario: scenario}
	slices.SortStableFunc(diffs, func(a, b Difference) int { return strings.Compare(a.Key, b.Key) })
	var scoped []Entry
	for _, e := range entries {
		if e.inScope(scenario) {
			scoped = append(scoped, e)
		}
	}
	used := make([]bool, len(scoped))
	for _, d := range diffs {
		for i := range scoped {
			if MatchPath(scoped[i].Path, d.Key) {
				used[i] = true
				d.Entry = &scoped[i]
				break
			}
		}
		rep.Differences = append(rep.Differences, d)
	}
	for i, e := range scoped {
		if !used[i] {
			rep.Stale = append(rep.Stale, e)
		}
	}
	return rep
}

func (r *replayer) hostPath(key string) (string, error) {
	switch {
	case strings.HasPrefix(key, "HOME/"):
		return filepath.Join(r.env.Home, filepath.FromSlash(key[len("HOME/"):])), nil
	case strings.HasPrefix(key, "PROJECT/"):
		return filepath.Join(r.env.Project, filepath.FromSlash(key[len("PROJECT/"):])), nil
	}
	return "", fmt.Errorf("bad tree path %q", key)
}

func (r *replayer) blob(sha string) (string, error) {
	data, err := os.ReadFile(filepath.Join(r.blobs, sha))
	if err != nil {
		return "", fmt.Errorf("blob %s: %w", sha, err)
	}
	return string(data), nil
}

// materialiseSeed writes the seed files, taken from the 00-seed tree, into the sandbox.
func (r *replayer) materialiseSeed(seed []string) error {
	if len(seed) == 0 {
		return nil
	}
	text, err := os.ReadFile(filepath.Join(r.seedScDir, "00-seed", "tree.txt"))
	if err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	lines, err := parseTree(string(text))
	if err != nil {
		return fmt.Errorf("00-seed: %w", err)
	}
	byPath := map[string]treeLine{}
	for _, l := range lines {
		byPath[l.path] = l
	}
	// Symlinks are created in a second pass: on Windows os.Symlink makes a file symlink when
	// the target does not exist yet, so a link to a directory must follow its target.
	var links []treeLine
	for _, key := range seed {
		l, ok := byPath[key]
		if !ok {
			return fmt.Errorf("seed key %q is missing from 00-seed/tree.txt", key)
		}
		if l.kind == "symlink" {
			links = append(links, l)
			continue
		}
		p, err := r.hostPath(r.denormalise(key))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		switch l.kind {
		case "dir":
			err = os.MkdirAll(p, 0o755)
		default:
			var data []byte
			if data, err = os.ReadFile(filepath.Join(r.seedBlobs, l.sha)); err != nil {
				return fmt.Errorf("seed blob %s: %w", l.sha, err)
			}
			content := string(data)
			mode := fs.FileMode(0o644)
			if l.mode == "0755" {
				mode = 0o755
			}
			if err = os.WriteFile(p, []byte(r.denormalise(content)), mode); err == nil {
				err = os.Chmod(p, mode)
			}
		}
		if err != nil {
			return err
		}
	}
	for _, l := range links {
		p, err := r.hostPath(r.denormalise(l.path))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.Symlink(r.denormalise(l.target), p); err != nil {
			return err
		}
	}
	return nil
}

// editJSON is one entry of a step's edits.json.
type editJSON struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Append  bool   `json:"append"`
}

// ErrEditTargetMissing marks an append edit whose file the CLI under test never wrote, which
// Replay reports as an error because the step cannot be set up.
var ErrEditTargetMissing = errors.New("append target missing")

// applyEdits applies the step's edits.json, if any, in order: an append needs the file to
// exist, anything else overwrites it, creating parents. Path and content are denormalised.
func (r *replayer) applyEdits(stepDir string) error {
	data, ok, err := readOptional(filepath.Join(stepDir, "edits.json"))
	if err != nil || !ok {
		return err
	}
	var edits []editJSON
	if err := json.Unmarshal([]byte(data), &edits); err != nil {
		return fmt.Errorf("edits.json: %w", err)
	}
	for _, e := range edits {
		p, err := r.hostPath(r.denormalise(e.Path))
		if err != nil {
			return err
		}
		content := r.denormalise(e.Content)
		if e.Append {
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("append to %s: %w: %w", e.Path, ErrEditTargetMissing, err)
			}
			if err != nil {
				return fmt.Errorf("append to %s: %w", e.Path, err)
			}
			_, werr := f.WriteString(content)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return werr
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func readOptional(p string) (string, bool, error) {
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(data), true, nil
}

// replayStep runs one step and compares everything the golden step recorded.
func (r *replayer) replayStep(step string) ([]Difference, error) {
	stepDir := filepath.Join(r.scDir, step)
	prefix := r.opts.Scenario + "/" + step + "/"
	golden := map[string]item{}
	produced := map[string]item{}

	cmd, hasCmd, err := readOptional(filepath.Join(stepDir, "cmd"))
	if err != nil {
		return nil, err
	}
	if err := r.applyEdits(stepDir); err != nil {
		return nil, err
	}
	var res Result
	if hasCmd {
		args := strings.Fields(r.denormalise(cmd))
		if len(args) > 0 && args[0] == "agent-config" {
			args = args[1:]
		}
		if res, err = r.opts.Run(r.env, args); err != nil {
			return nil, fmt.Errorf("run %v: %w", args, err)
		}
	}
	treeText, hasTree, err := readOptional(filepath.Join(stepDir, "tree.txt"))
	if err != nil {
		return nil, err
	}
	var snap []snapEntry
	if hasTree {
		if snap, err = r.snapshot(); err != nil {
			return nil, err
		}
	}
	// Like the recorder: one LearnStamps per step, before Learn and any Text call.
	texts := []string{res.Stdout, res.Stderr}
	for _, e := range snap {
		texts = append(texts, e.path, e.target, string(e.raw))
	}
	r.norm.LearnStamps(texts...)
	if hasTree {
		for _, e := range snap {
			if e.kind == "file" {
				r.norm.Learn(e.raw)
			}
		}
	}
	if hasCmd {
		produced["stdout"] = item{kind: "text", text: r.norm.Text(res.Stdout)}
		produced["stderr"] = item{kind: "text", text: r.norm.Text(res.Stderr)}
		produced["exit_code"] = item{kind: "text", text: fmt.Sprintf("%d\n", res.ExitCode)}
		for _, name := range []string{"stdout", "stderr", "exit_code"} {
			text, ok, err := readOptional(filepath.Join(stepDir, name))
			if err != nil {
				return nil, err
			}
			if ok {
				golden[name] = item{kind: "text", text: text}
			}
		}
	}
	if hasTree {
		for name, rel := range map[string]string{
			"config.json":   filepath.Join(".config", "agent-config", "config.json"),
			"manifest.json": filepath.Join(".local", "state", "agent-config", "manifest.json"),
		} {
			text, ok, err := readOptional(filepath.Join(stepDir, name))
			if err != nil {
				return nil, err
			}
			if ok {
				golden[name] = item{kind: "text", text: text}
			}
			data, ok, err := readOptional(filepath.Join(r.env.Home, rel))
			if err != nil {
				return nil, err
			}
			if ok {
				produced[name] = item{kind: "text", text: r.norm.Text(data)}
			}
		}
		lines, err := parseTree(treeText)
		if err != nil {
			return nil, err
		}
		for _, l := range lines {
			it := item{kind: l.kind, mode: l.mode, target: l.target}
			if l.kind == "file" {
				if it.text, err = r.blob(l.sha); err != nil {
					return nil, err
				}
			}
			golden[l.path] = it
		}
		for _, e := range snap {
			it := item{kind: e.kind, target: r.norm.Text(e.target)}
			if e.kind == "file" {
				it.mode = "0644"
				if e.exec {
					it.mode = "0755"
				}
				it.text = r.norm.Text(string(e.raw))
			}
			produced[r.norm.Text(e.path)] = it
		}
	}
	if r.opts.Record != "" {
		if err := r.record(step, stepDir, hasCmd, res, hasTree, snap, produced); err != nil {
			return nil, fmt.Errorf("record: %w", err)
		}
	}
	if r.opts.Canonical != nil {
		for _, m := range []map[string]item{golden, produced} {
			for k, it := range m {
				if it.hasText() {
					it.text = r.opts.Canonical(k, it.text)
					m[k] = it
				}
			}
		}
	}
	return compareItems(prefix, golden, produced), nil
}

// recordMu guards the shared _blobs directory: scenarios replay in parallel.
var recordMu sync.Mutex

func writeRecord(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// record writes what one step produced under opts.Record in the golden layout.
func (r *replayer) record(step, stepDir string, hasCmd bool, res Result, hasTree bool, snap []snapEntry, produced map[string]item) error {
	out := filepath.Join(r.opts.Record, r.opts.Scenario, step)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	for _, name := range []string{"cmd", "edits.json"} {
		data, err := os.ReadFile(filepath.Join(stepDir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := writeRecord(filepath.Join(out, name), data); err != nil {
			return err
		}
	}
	names := []string{}
	if hasCmd {
		names = append(names, "stdout", "stderr", "exit_code")
	}
	if hasTree {
		names = append(names, "config.json", "manifest.json")
	}
	for _, name := range names {
		if it, ok := produced[name]; ok {
			if err := writeRecord(filepath.Join(out, name), []byte(it.text)); err != nil {
				return err
			}
		}
	}
	if !hasTree {
		return nil
	}
	lines := make([]string, 0, len(snap))
	for _, e := range snap {
		path := r.norm.Text(e.path)
		switch e.kind {
		case "dir":
			lines = append(lines, path+"/\tdir")
		case "symlink":
			lines = append(lines, path+"\tsymlink\t"+r.norm.Text(e.target))
		default:
			content := []byte(r.norm.Text(string(e.raw)))
			sum := sha256Hex(content)
			if err := r.putRecordBlob(sum, content); err != nil {
				return err
			}
			mode := "0644"
			if e.exec {
				mode = "0755"
			}
			lines = append(lines, path+"\t"+mode+"\t"+sum)
		}
	}
	slices.Sort(lines)
	lines = slices.Compact(lines)
	treeText := strings.Join(lines, "\n")
	if len(lines) > 0 {
		treeText += "\n"
	}
	return writeRecord(filepath.Join(out, "tree.txt"), []byte(treeText))
}

func (r *replayer) putRecordBlob(sum string, content []byte) error {
	recordMu.Lock()
	defer recordMu.Unlock()
	p := filepath.Join(r.opts.Record, "_blobs", sum)
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	return writeRecord(p, content)
}

func compareItems(prefix string, golden, produced map[string]item) []Difference {
	keys := map[string]bool{}
	for k := range golden {
		keys[k] = true
	}
	for k := range produced {
		keys[k] = true
	}
	var out []Difference
	for k := range keys {
		g, inG := golden[k]
		p, inP := produced[k]
		d := Difference{Key: prefix + k}
		switch {
		case inG && !inP:
			d.Kind, d.Note = "missing", g.describe()
			if g.hasText() {
				d.Golden = g.text
				d.Diff = UnifiedDiff("golden/"+d.Key, "go/"+d.Key, g.text, "")
			}
		case !inG && inP:
			d.Kind, d.Note = "extra", p.describe()
			if p.hasText() {
				d.Produced = p.text
				d.Diff = UnifiedDiff("golden/"+d.Key, "go/"+d.Key, "", p.text)
			}
		case g == p:
			continue
		default:
			d.Kind = "differs"
			if g.kind != p.kind || g.mode != p.mode || g.target != p.target {
				d.Note = "golden " + g.describe() + ", go " + p.describe()
			}
			if g.hasText() && p.hasText() {
				d.Golden, d.Produced = g.text, p.text
				d.Diff = UnifiedDiff("golden/"+d.Key, "go/"+d.Key, g.text, p.text)
			}
		}
		out = append(out, d)
	}
	return out
}

// snapEntry is one entry under the sandbox home or project directory.
type snapEntry struct {
	path   string // "HOME/rel" or "PROJECT/rel"
	kind   string // dir, file, symlink
	exec   bool
	raw    []byte
	target string
}

// backupsDir is where the TS CLI mirrors a taken-over file's absolute path under a stamp.
const backupsDir = ".local/state/agent-config/backups/"

// hostBackupAncestor reports whether rel (relative to HOME) is a directory inside a backup
// stamp that mirrors the sandbox root or one of its ancestors, such as backups/<stamp>/tmp.
func (r *replayer) hostBackupAncestor(rel string) bool {
	rest, ok := strings.CutPrefix(rel, backupsDir)
	if !ok {
		return false
	}
	_, mirrored, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	roots := []string{r.env.Root}
	if real, err := filepath.EvalSymlinks(r.env.Root); err == nil {
		roots = append(roots, real)
	}
	var mirrors []string
	for _, root := range roots {
		mirrors = append(mirrors, strings.TrimPrefix(filepath.ToSlash(root), "/"))
		if runtime.GOOS == "windows" {
			// agi mirrors C:\x\y under a stamp as <volume>\<rest>, i.e. C/x/y.
			for _, f := range WindowsPathForms(root) {
				if !strings.ContainsAny(f, `\:`) {
					mirrors = append(mirrors, f)
				}
			}
		}
	}
	for _, root := range mirrors {
		if root == mirrored || strings.HasPrefix(root, mirrored+"/") {
			return true
		}
	}
	return false
}

// snapshot lists every entry under the sandbox home and project directories, like the recorder.
func (r *replayer) snapshot() ([]snapEntry, error) {
	var entries []snapEntry
	for _, base := range []struct{ prefix, dir string }{{"HOME", r.env.Home}, {"PROJECT", r.env.Project}} {
		err := filepath.WalkDir(base.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == base.dir {
				return nil
			}
			rel, _ := filepath.Rel(base.dir, p)
			e := snapEntry{path: base.prefix + "/" + filepath.ToSlash(rel)}
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			switch {
			case info.Mode()&fs.ModeSymlink != 0:
				e.kind = "symlink"
				if e.target, err = os.Readlink(p); err != nil {
					return err
				}
			case info.IsDir():
				if base.prefix == "HOME" && r.hostBackupAncestor(filepath.ToSlash(rel)) {
					// Host temp directories mirrored inside a backup directory differ per
					// machine; their descendants are still compared.
					return nil
				}
				e.kind = "dir"
			default:
				e.kind = "file"
				e.exec = info.Mode().Perm()&0o100 != 0
				if e.raw, err = os.ReadFile(p); err != nil {
					return err
				}
			}
			entries = append(entries, e)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return entries, nil
}

// removeSandbox deletes the replay sandbox, first restoring the owner write bit on every
// directory so a read-only directory left by the run under test cannot block removal.
func removeSandbox(root string) error {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if info, ierr := d.Info(); ierr == nil && info.Mode().Perm()&0o700 != 0o700 {
				_ = os.Chmod(p, info.Mode().Perm()|0o700)
			}
		}
		return nil
	})
	return os.RemoveAll(root)
}
