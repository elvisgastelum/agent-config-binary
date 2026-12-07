package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// hookrecFS holds the Node shim that runs one TS hook test file and logs its calls.
//
//go:embed hookrec/*.mjs
var hookrecFS embed.FS

// hookTimeout bounds one TS test file run; statusline runs get statuslineTimeout.
const (
	hookTimeout       = 10 * time.Minute
	statuslineTimeout = 30 * time.Second
)

// HooksOptions configures RecordHooks. Out is the fixture directory (testdata/hooks).
type HooksOptions struct {
	Repo, TSDir, Out, Node, Pnpm, Bash, Root string
}

func cmdHooks(args []string, stderr io.Writer) error {
	fs := newFlagSet("hooks", stderr)
	opts := HooksOptions{}
	fs.StringVar(&opts.Repo, "repo", defaultRepo, "TypeScript agent-config git URL")
	fs.StringVar(&opts.TSDir, "ts-dir", "", "existing checkout of the TS_REF tag")
	fs.StringVar(&opts.Out, "out", "", "fixture directory (default <root>/testdata/hooks)")
	fs.StringVar(&opts.Node, "node", "", "node binary (default: PATH lookup)")
	fs.StringVar(&opts.Pnpm, "pnpm", "", "pnpm binary for the TS dev dependencies (default: PATH lookup)")
	fs.StringVar(&opts.Bash, "bash", "", "bash binary for the status line (default: PATH lookup)")
	if err := fs.Parse(args); err != nil {
		return errUsage
	}
	root, err := repoRoot()
	if err != nil {
		return err
	}
	opts.Root = root
	if opts.Out == "" {
		opts.Out = filepath.Join(root, "testdata", "hooks")
	}
	return RecordHooks(opts, stderr)
}

// fixtureWriter stores blobs and trees under the fixture directory as they are met.
type fixtureWriter struct {
	out   string
	blobs map[string]bool
	trees map[string]bool
}

func (w *fixtureWriter) putBlob(data []byte) (string, error) {
	sum := sha256Hex(data)
	if w.blobs[sum] {
		return sum, nil
	}
	if err := os.WriteFile(filepath.Join(w.out, "_blobs", sum), data, 0o644); err != nil {
		return "", err
	}
	w.blobs[sum] = true
	return sum, nil
}

// putTree stores entries as _trees/<sha256 of their JSON>.json; no entries is the empty id.
func (w *fixtureWriter) putTree(entries []hookfixtures.Entry) (string, error) {
	if len(entries) == 0 {
		return "", nil
	}
	data, err := encodeJSON(entries)
	if err != nil {
		return "", err
	}
	sum := sha256Hex(data)
	if w.trees[sum] {
		return sum, nil
	}
	if err := os.WriteFile(filepath.Join(w.out, "_trees", sum+".json"), data, 0o644); err != nil {
		return "", err
	}
	w.trees[sum] = true
	return sum, nil
}

// encodeJSON is two-space indented JSON without HTML escaping, newline terminated.
func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (w *fixtureWriter) writeJSON(name string, v any) error {
	data, err := encodeJSON(v)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(w.out, name), data, 0o644)
}

// normalizer turns recorder-specific absolute paths back into placeholders.
type normalizer struct{ pairs []string }

func newNormalizer(sandbox, tsDir string) normalizer {
	pairs := []string{sandbox, hookfixtures.Placeholder, tsDir, hookfixtures.TSPlaceholder}
	if real, err := filepath.EvalSymlinks(tsDir); err == nil && real != tsDir {
		pairs = append(pairs, real, hookfixtures.TSPlaceholder)
	}
	return normalizer{pairs: pairs}
}

func (n normalizer) apply(s string) string { return strings.NewReplacer(n.pairs...).Replace(s) }

// hookSandbox is a fresh sandbox root (symlinks resolved) with home, tmp, project and a bin
// directory of symlinks to the given tools.
func hookSandbox(tools map[string]string) (string, error) {
	tmp, err := os.MkdirTemp("", "agi-hooks-sb-*")
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return "", err
	}
	for _, d := range []string{"home", "tmp", "project", "bin"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			_ = os.RemoveAll(root)
			return "", err
		}
	}
	for name, target := range tools {
		if err := os.Symlink(target, filepath.Join(root, "bin", name)); err != nil {
			_ = os.RemoveAll(root)
			return "", err
		}
	}
	return root, nil
}

// lookTool resolves flagPath, or name on PATH, to an absolute path.
func lookTool(flagPath, name string) (string, error) {
	if flagPath != "" {
		return filepath.Abs(flagPath)
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("%s not found on PATH: %w", name, err)
	}
	return filepath.Abs(p)
}

// hookRecorder records the hook suites and the status line into one fixture directory.
type hookRecorder struct {
	tsDir, tsRef, tsCommit, nodeBin, nodeVersion, gitBin, bashBin, root, work string
	w                                                                         *fixtureWriter
	log                                                                       io.Writer
	home                                                                      string
	counts                                                                    map[string]int
	// tools are the status line's PATH tools by name, set by recordStatusline.
	tools map[string]string
	// used holds the ids of the trees the written cases refer to.
	used map[string]bool
}

// RecordHooks checks out the pinned TS CLI, runs each hook test file under the
// hookrec shim and the status line script against its cases, and rebuilds opts.Out.
func RecordHooks(opts HooksOptions, log io.Writer) error {
	ref, err := ReadTSRef(opts.Root)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(opts.Out)
	if err != nil {
		return err
	}
	home := paths.FromOS().Home()
	if err := checkOut(out, opts.Root, home); err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "agi-hooks-ts-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	tsDir, _, err := Checkout(opts.Repo, opts.TSDir, ref, work)
	if err != nil {
		return err
	}
	commit, err := git("-C", tsDir, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	nodeBin, nodeVersion, err := ResolveNode(opts.Node)
	if err != nil {
		return err
	}
	gitBin, err := lookTool("", "git")
	if err != nil {
		return err
	}
	bashBin, err := lookTool(opts.Bash, "bash")
	if err != nil {
		return err
	}
	if err := installDevDeps(tsDir, opts.Pnpm, log); err != nil {
		return err
	}
	shim := filepath.Join(work, "hookrec")
	if err := writeShim(shim); err != nil {
		return err
	}
	// Record into a sibling directory and swap it in at the end, so a failed
	// recording leaves the old fixtures untouched.
	final := out
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	out, err = os.MkdirTemp(filepath.Dir(final), ".hooks-recording-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(out) }()
	for _, d := range []string{"_blobs", "_trees"} {
		if err := os.MkdirAll(filepath.Join(out, d), 0o755); err != nil {
			return err
		}
	}
	r := &hookRecorder{
		tsDir: tsDir, tsRef: ref, tsCommit: commit, nodeBin: nodeBin, nodeVersion: nodeVersion,
		gitBin: gitBin, bashBin: bashBin, root: opts.Root, work: work, log: log, home: home,
		w:      &fixtureWriter{out: out, blobs: map[string]bool{}, trees: map[string]bool{}},
		counts: map[string]int{}, used: map[string]bool{},
	}
	for _, name := range hookfixtures.Suites() {
		if err := r.recordSuite(name, shim); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	if err := r.recordStatusline(); err != nil {
		return fmt.Errorf("statusline: %w", err)
	}
	if err := r.gc(r.used); err != nil {
		return err
	}
	if err := r.writeSource(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "README.md"), []byte(hooksReadme(ref, commit, nodeVersion)), 0o644); err != nil {
		return err
	}
	if err := os.Chmod(out, 0o755); err != nil {
		return err
	}
	if err := os.RemoveAll(final); err != nil {
		return err
	}
	if err := os.Rename(out, final); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(log, "recorded %d blobs, %d trees into %s\n", len(r.w.blobs), len(r.w.trees), final)
	return nil
}

// installDevDeps runs `pnpm install --frozen-lockfile --ignore-scripts` in the TS checkout
// unless node_modules exists: the test files import src/*.ts, which imports jsonc-parser.
func installDevDeps(tsDir, pnpmFlag string, log io.Writer) error {
	if _, err := os.Stat(filepath.Join(tsDir, "node_modules")); err == nil {
		return nil
	}
	pnpm, err := lookTool(pnpmFlag, "pnpm")
	if err != nil {
		return err
	}
	cmd := exec.Command(pnpm, "install", "--frozen-lockfile", "--ignore-scripts")
	cmd.Dir = tsDir
	var outBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outBuf, &outBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("pnpm install in %s: %w: %s", tsDir, err, strings.TrimSpace(outBuf.String()))
	}
	_, _ = fmt.Fprintf(log, "installed TS dev dependencies in %s\n", tsDir)
	return nil
}

func writeShim(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return fs.WalkDir(hookrecFS, "hookrec", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := hookrecFS.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, filepath.Base(p)), data, 0o644)
	})
}

// rawEntry is one snapshot entry as run.mjs logs it; Content is base64.
type rawEntry struct {
	Path    string  `json:"path"`
	Dir     bool    `json:"dir"`
	Content *string `json:"content"`
	Exec    bool    `json:"exec"`
	Link    string  `json:"link"`
	Git     string  `json:"git"`
}

// rawRecord is one JSON line of run.mjs.
type rawRecord struct {
	Seq    int                   `json:"seq"`
	Test   string                `json:"test"`
	Kind   string                `json:"kind"`
	Asset  string                `json:"asset"`
	Func   string                `json:"func"`
	Args   json.RawMessage       `json:"args"`
	Result json.RawMessage       `json:"result"`
	Throws *string               `json:"throws"`
	Cwd    string                `json:"cwd"`
	Env    map[string]string     `json:"env"`
	Argv   []string              `json:"argv"`
	Src    string                `json:"src"`
	Via    []string              `json:"via"`
	Assert string                `json:"assert"`
	Tree   []rawEntry            `json:"tree"`
	Hook   *hookfixtures.HookRun `json:"hook"`
}

func (r *hookRecorder) recordSuite(name, shim string) error {
	sb, err := hookSandbox(map[string]string{"node": r.nodeBin, "git": r.gitBin})
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(sb) }()
	test := filepath.Join(r.tsDir, "tests", name+".test.ts")
	logFile := filepath.Join(r.work, name+".jsonl")
	ctx, cancel := context.WithTimeout(context.Background(), hookTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.nodeBin, filepath.Join(shim, "run.mjs"), test, logFile)
	cmd.Dir = filepath.Join(sb, "project")
	cmd.Env = []string{
		"PATH=" + filepath.Join(sb, "bin"), "HOME=" + filepath.Join(sb, "home"),
		"TMPDIR=" + filepath.Join(sb, "tmp"), "NO_COLOR=1", "TZ=UTC", "LC_ALL=C",
		"HOOKREC_SANDBOX=" + sb,
	}
	var outBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &outBuf, &outBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("node run.mjs %s: %w\n%s", test, err, outBuf.String())
	}
	data, err := os.ReadFile(logFile)
	if err != nil {
		return err
	}
	norm := newNormalizer(sb, r.tsDir)
	suite := hookfixtures.Suite{Name: name, Test: "tests/" + name + ".test.ts", Asset: "assets/" + name + ".mjs"}
	for i, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var rec rawRecord
		if err := json.Unmarshal([]byte(norm.apply(string(line))), &rec); err != nil {
			return fmt.Errorf("%s line %d: %w", logFile, i+1, err)
		}
		c, err := r.toCase(rec, norm)
		if err != nil {
			return fmt.Errorf("%s line %d: %w", logFile, i+1, err)
		}
		suite.Cases = append(suite.Cases, c)
		r.use(c.Tree)
	}
	if len(suite.Cases) == 0 {
		return fmt.Errorf("%s recorded no cases", test)
	}
	if err := r.writeChecked(name+".json", suite, sb); err != nil {
		return err
	}
	r.counts[name] = len(suite.Cases)
	_, _ = fmt.Fprintf(r.log, "recorded %d cases of %s\n", len(suite.Cases), suite.Test)
	return nil
}

func (r *hookRecorder) toCase(rec rawRecord, norm normalizer) (hookfixtures.Case, error) {
	label := rec.Func
	if rec.Kind == hookfixtures.KindSpawn {
		label = "spawn"
	}
	c := hookfixtures.Case{
		Name: fmt.Sprintf("%03d-%s", rec.Seq, label), Test: rec.Test, Src: rec.Src, Via: rec.Via,
		Assert: rec.Assert, Kind: rec.Kind, Asset: rec.Asset, Func: rec.Func, Args: rec.Args,
		Result: rec.Result, Cwd: rec.Cwd, Env: rec.Env, Argv: rec.Argv, Hook: rec.Hook,
	}
	if rec.Throws != nil {
		c.Throws = *rec.Throws
		if c.Throws == "" {
			c.Throws = "(empty message)"
		}
	}
	if c.Kind != hookfixtures.KindCall && c.Kind != hookfixtures.KindSpawn {
		return c, fmt.Errorf("unknown kind %q", c.Kind)
	}
	id, err := r.storeTree(pruneTree(rec.Tree, mentions(c)), norm)
	if err != nil {
		return c, err
	}
	c.Tree = id
	if c.Hook == nil {
		return c, nil
	}
	verr := r.verifyHook(c)
	if verr == nil {
		return c, nil
	}
	// The pruned tree missed something the hook reads: keep the whole snapshot.
	if c.Tree, err = r.storeTree(rec.Tree, norm); err != nil {
		return c, err
	}
	if err := r.verifyHook(c); err != nil {
		return c, fmt.Errorf("%s: replay differs even with the whole tree: %w", c.Src, err)
	}
	_, _ = fmt.Fprintf(r.log, "%s %s: kept the whole tree (%v)\n", c.Name, c.Src, verr)
	return c, nil
}

// use marks a tree id as referenced by a written case.
func (r *hookRecorder) use(id string) {
	if id != "" {
		r.used[id] = true
	}
}

// storeTree stores the blobs and tree of a snapshot and returns the tree id.
func (r *hookRecorder) storeTree(raw []rawEntry, norm normalizer) (string, error) {
	entries := make([]hookfixtures.Entry, 0, len(raw))
	for _, e := range raw {
		entry := hookfixtures.Entry{Path: e.Path, Dir: e.Dir, Exec: e.Exec, Link: e.Link, Git: e.Git}
		if e.Content != nil {
			content, err := base64.StdEncoding.DecodeString(*e.Content)
			if err != nil {
				return "", fmt.Errorf("%s: %w", e.Path, err)
			}
			sum, err := r.w.putBlob([]byte(norm.apply(string(content))))
			if err != nil {
				return "", err
			}
			entry.Blob = sum
		}
		entries = append(entries, entry)
	}
	return r.w.putTree(entries)
}

// mentions lists every recorded string of a case that may name a sandbox path the
// hook reads. TMPDIR is left out: it names the directory holding every test's files.
func mentions(c hookfixtures.Case) []string {
	out := []string{string(c.Args), c.Cwd}
	out = append(out, c.Argv...)
	addEnv := func(env map[string]string) {
		for k, v := range env {
			if k != "TMPDIR" {
				out = append(out, v)
			}
		}
	}
	addEnv(c.Env)
	if c.Hook != nil {
		out = append(out, c.Hook.Stdin, c.Hook.Cwd)
		addEnv(c.Hook.Env)
	}
	// Shell commands may escape spaces ("a\\ b", JSON-encoded in args and stdin).
	for _, m := range out {
		if strings.Contains(m, `\\ `) {
			out = append(out, strings.ReplaceAll(m, `\\ `, " "))
		}
	}
	return out
}

// named reports whether a mention names the sandbox path rel as a whole path component.
func named(rel string, mentions []string) bool {
	needle := hookfixtures.Placeholder + "/" + rel
	for _, m := range mentions {
		for rest := m; ; {
			i := strings.Index(rest, needle)
			if i < 0 {
				break
			}
			rest = rest[i+len(needle):]
			// A deeper path ("/" next) names only this entry's parents, which keep follows.
			if rest == "" || rest[0] != '/' && !isNameByte(rest[0]) {
				return true
			}
		}
	}
	return false
}

func isNameByte(b byte) bool {
	return b == '_' || b == '-' || b == '.' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// pruneTree keeps the entries a case names, everything under them and their parents.
// Tests remove their temporary directories only at the end, so a whole snapshot holds
// every earlier test's files too.
func pruneTree(entries []rawEntry, mentions []string) []rawEntry {
	var roots []string
	for _, e := range entries {
		if named(e.Path, mentions) {
			roots = append(roots, e.Path)
		}
	}
	keep := func(p string) bool {
		for _, root := range roots {
			if p == root || strings.HasPrefix(p, root+"/") || strings.HasPrefix(root, p+"/") {
				return true
			}
		}
		return false
	}
	var out []rawEntry
	for _, e := range entries {
		if keep(e.Path) {
			out = append(out, e)
		}
	}
	return out
}

// verifyHook reruns a case's hook in a fresh sandbox holding only its stored tree and
// checks that stdout, stderr and the exit code match the recording.
func (r *hookRecorder) verifyHook(c hookfixtures.Case) error {
	sb, err := hookSandbox(map[string]string{"node": r.nodeBin, "git": r.gitBin})
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(sb) }()
	if err := hookfixtures.Materialize(r.w.out, c.Tree, sb); err != nil {
		return err
	}
	expand := func(s string) string {
		return strings.ReplaceAll(hookfixtures.Expand(s, sb), hookfixtures.TSPlaceholder, r.tsDir)
	}
	args := []string{filepath.Join(r.tsDir, "assets", c.Asset)}
	if c.Kind == hookfixtures.KindSpawn {
		args = nil
		for _, a := range c.Argv[1:] {
			args = append(args, expand(a))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), statuslineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.nodeBin, args...)
	cmd.Dir = expand(c.Hook.Cwd)
	cmd.Env = append([]string{"PATH=" + filepath.Join(sb, "bin")}, hookfixtures.ExpandEnv(c.Hook.Env, sb)...)
	cmd.Stdin = strings.NewReader(expand(c.Hook.Stdin))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || ctx.Err() != nil {
			return err
		}
		code = exitErr.ExitCode()
	}
	norm := newNormalizer(sb, r.tsDir)
	got := hookfixtures.HookRun{Stdout: norm.apply(stdout.String()), Stderr: norm.apply(stderr.String()), ExitCode: code}
	if got.Stdout != c.Hook.Stdout || got.Stderr != c.Hook.Stderr || got.ExitCode != c.Hook.ExitCode {
		return fmt.Errorf("replay printed stdout %q stderr %q exit %d", got.Stdout, got.Stderr, got.ExitCode)
	}
	return nil
}

// gc removes blobs and trees no recorded case uses, such as whole snapshots a
// pruned tree replaced or the reverse.
func (r *hookRecorder) gc(trees map[string]bool) error {
	blobs := map[string]bool{}
	for id := range trees {
		entries, err := hookfixtures.LoadTree(r.w.out, id)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Blob != "" {
				blobs[e.Blob] = true
			}
		}
	}
	for dir, used := range map[string]map[string]bool{"_trees": trees, "_blobs": blobs} {
		entries, err := os.ReadDir(filepath.Join(r.w.out, dir))
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !used[strings.TrimSuffix(e.Name(), ".json")] {
				if err := os.Remove(filepath.Join(r.w.out, dir, e.Name())); err != nil {
					return err
				}
			}
		}
	}
	r.w.trees, r.w.blobs = trees, blobs
	return nil
}

// writeChecked writes name only when the encoded fixture holds no recorder path:
// not the sandbox, the TS checkout, the work directory or the real HOME.
func (r *hookRecorder) writeChecked(name string, v any, sb string) error {
	data, err := encodeJSON(v)
	if err != nil {
		return err
	}
	for _, leak := range []string{sb, r.tsDir, r.work, r.home} {
		if leak != "" && bytes.Contains(data, []byte(leak)) {
			return fmt.Errorf("%s would record the local path %s", name, leak)
		}
	}
	return os.WriteFile(filepath.Join(r.w.out, name), data, 0o644)
}

func (r *hookRecorder) writeSource() error {
	src := hookfixtures.Source{
		TSRef: r.tsRef, TSCommit: r.tsCommit, Node: r.nodeVersion,
		Assets:           map[string]string{},
		StatuslineScript: statuslineScript,
		Cases:            r.counts,
		Tools:            map[string]string{},
	}
	for name, bin := range map[string]string{"bash": r.bashBin, "jq": r.tools["jq"], "git": r.gitBin} {
		out, err := exec.Command(bin, "--version").Output()
		if err != nil {
			return fmt.Errorf("%s --version: %w", bin, err)
		}
		src.Tools[name], _, _ = strings.Cut(strings.TrimSpace(string(out)), "\n")
	}
	entries, err := os.ReadDir(filepath.Join(r.tsDir, "assets"))
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.tsDir, "assets", e.Name()))
		if err != nil {
			return err
		}
		src.Assets[e.Name()] = sha256Hex(data)
	}
	return r.w.writeJSON("source.json", src)
}

// hooksReadme is testdata/hooks/README.md; it carries the pins, so it is generated.
func hooksReadme(ref, commit, node string) string {
	suites := strings.Join(hookfixtures.Suites(), ", ")
	lines := []string{
		"# Hook fixtures",
		"",
		fmt.Sprintf("Recorded by `go run ./tools/golden hooks` from agent-config %s (commit %s) with node %s: each TS hook test file ran unmodified under the tools/golden/hookrec shim, which logged every call it made into assets/*.mjs and replayed every plain-JSON `decide` input as a real hook run (stdin in, stdout, stderr and exit code out); the status line cases ran `bash` on the recorded statusline.sh. Generated: re-record instead of editing.", ref, commit, node),
		"",
		"## Layout",
		"",
		"- `source.json`: the TS tag and commit, the node version, the sha256 of every assets/ file, the status line script and the case count of every suite.",
		fmt.Sprintf("- `<suite>.json` for %s: one case per call or hook spawn the TS test made, in order, with the test name, the asserting line (`src`) and its statement (`assert`).", suites),
		"- `statusline.json`: status line JSON inputs and what the recorded statusline.sh printed for each.",
		"- `_trees/<sha256>.json`: the sandbox file tree a case ran in, pruned to the paths the case names, their parents and everything under them; `_blobs/<sha256>`: file contents. Every case with a hook run was rerun against its pruned tree and matched (or keeps the whole tree); trees of calls without a hook run (non-decide helpers, decide with function arguments) are pruned the same way but not replay-checked.",
		"",
		fmt.Sprintf("Paths inside the sandbox are written as `%s` and the TS checkout as `%s`. Recorded environments leave PATH out: it was the recorder's own (node and git for the hooks; jq, git, basename and cat for the status line).", hookfixtures.Placeholder, hookfixtures.TSPlaceholder),
		"",
		"Load them with package `internal/hookfixtures`.",
		"",
	}
	return strings.Join(lines, "\n")
}
