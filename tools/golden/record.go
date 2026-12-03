package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// RecordOptions configures Record. Out is the golden root; each group writes to Out/<group>.
type RecordOptions struct {
	Repo, TSDir, Out, Node, Root string
	// Group is "", "all" or one group name.
	Group string
	Jobs  int
}

// goldenStep is one step directory a scenario can record; tree steps also record the file tree.
type goldenStep struct {
	name string
	tree bool
}

// goldenSteps lists every step directory a scenario can record, in run order.
var goldenSteps = []goldenStep{
	{"00-seed", true}, {"01-apply", true}, {"02-reapply", true}, {"03-status", false},
	{"04-status-json", false}, {"05-doctor", false}, {"06-doctor-json", false},
	{"07-catalog-json", false}, {"08-uninstall", true}, {"09-status-after", false},
}

type cliResult struct {
	stdout, stderr string
	code           int
}

type recorder struct {
	tsDir, tsVersion, nodeBin, nodeVersion, out string
	log                                         io.Writer

	mu    sync.Mutex
	blobs map[string]bool
}

// Record checks out the pinned TS CLI and rebuilds the golden tree of each selected group
// under opts.Out/<group>.
func Record(opts RecordOptions, log io.Writer) error {
	groups, err := parseGroup(opts.Group)
	if err != nil {
		return err
	}
	ref, err := ReadTSRef(opts.Root)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(opts.Out)
	if err != nil {
		return err
	}
	home := paths.FromOS().Home()
	for _, g := range groups {
		if err := checkOut(filepath.Join(root, g), opts.Root, home); err != nil {
			return err
		}
	}
	work, err := os.MkdirTemp("", "agi-golden-ts-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(work) }()
	tsDir, version, err := Checkout(opts.Repo, opts.TSDir, ref, work)
	if err != nil {
		return err
	}
	nodeBin, nodeVersion, err := ResolveNode(opts.Node)
	if err != nil {
		return err
	}
	newRecorder := func(out string) *recorder {
		return &recorder{tsDir: tsDir, tsVersion: version, nodeBin: nodeBin, nodeVersion: nodeVersion, out: out, log: log, blobs: map[string]bool{}}
	}
	if err := newRecorder(root).checkCoverage(); err != nil {
		return err
	}
	for _, g := range groups {
		out := filepath.Join(root, g)
		r := newRecorder(out)
		if err := os.RemoveAll(out); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(out, "_blobs"), 0o755); err != nil {
			return err
		}
		var names []string
		var run func(i int) error
		if g == groupBase {
			scenarios := Scenarios()
			for _, sc := range scenarios {
				names = append(names, sc.Name)
			}
			run = func(i int) error { return r.recordScenario(scenarios[i]) }
		} else {
			flows := FlowsIn(g)
			for _, f := range flows {
				names = append(names, f.Name)
			}
			run = func(i int) error { return r.recordFlow(flows[i]) }
		}
		if err := runCases(g, names, opts.Jobs, run, log); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(log, "recorded %d cases, %d blobs into %s\n", len(names), len(r.blobs), out)
	}
	return nil
}

// runCases runs run(i) for every name with up to jobs workers and joins the errors.
func runCases(group string, names []string, jobs int, run func(i int) error, log io.Writer) error {
	queue := make(chan int)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var errs []error
	for w := 0; w < max(jobs, 1); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				if err := run(i); err != nil {
					errMu.Lock()
					errs = append(errs, fmt.Errorf("%s/%s: %w", group, names[i], err))
					errMu.Unlock()
					continue
				}
				_, _ = fmt.Fprintf(log, "recorded %s/%s\n", group, names[i])
			}
		}()
	}
	for i := range names {
		queue <- i
	}
	close(queue)
	wg.Wait()
	return errors.Join(errs...)
}

// resolveExisting cleans p and resolves symlinks in its deepest existing ancestor.
func resolveExisting(p string) (string, error) {
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rest := ""
	for cur := p; ; cur = filepath.Dir(cur) {
		if real, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(real, rest), nil
		}
		if cur == filepath.Dir(cur) {
			return p, nil
		}
		rest = filepath.Join(filepath.Base(cur), rest)
	}
}

// checkOut refuses an --out directory that is, or contains, the repo or HOME, or that
// holds files but does not look like a golden tree (no _blobs directory).
func checkOut(out, repoRoot, home string) error {
	realOut, err := resolveExisting(out)
	if err != nil {
		return err
	}
	if realOut == string(filepath.Separator) {
		return fmt.Errorf("refusing to replace %s", out)
	}
	for _, protected := range []string{repoRoot, home} {
		if protected == "" {
			continue
		}
		real, err := resolveExisting(protected)
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(realOut, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("refusing to replace %s: it is or contains %s", out, protected)
		}
	}
	entries, err := os.ReadDir(realOut)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	if info, err := os.Stat(filepath.Join(realOut, "_blobs")); err != nil || !info.IsDir() {
		return fmt.Errorf("refusing to replace %s: not empty and has no _blobs directory, so it is not a golden tree", out)
	}
	return nil
}

// ResolveNode returns the real node binary and its version.
func ResolveNode(flagPath string) (string, string, error) {
	node := flagPath
	if node == "" {
		p, err := exec.LookPath("node")
		if err != nil {
			return "", "", err
		}
		node = p
	}
	exe, err := exec.Command(node, "-p", "process.execPath").Output()
	if err != nil {
		return "", "", fmt.Errorf("node -p process.execPath: %w", err)
	}
	ver, err := exec.Command(node, "--version").Output()
	if err != nil {
		return "", "", fmt.Errorf("node --version: %w", err)
	}
	return strings.TrimSpace(string(exe)), strings.TrimSpace(string(ver)), nil
}

// sandbox is the isolated HOME/project/bin environment of one CLI session.
type sandbox struct{ root, home, project, bin string }

func (r *recorder) newSandbox() (*sandbox, error) {
	root, err := os.MkdirTemp("", "agi-golden-*")
	if err != nil {
		return nil, err
	}
	sb := &sandbox{root: root, home: filepath.Join(root, "home"), project: filepath.Join(root, "project"), bin: filepath.Join(root, "bin")}
	for _, d := range []string{sb.home, sb.project, sb.bin} {
		if err := os.Mkdir(d, 0o755); err != nil {
			_ = os.RemoveAll(root)
			return nil, err
		}
	}
	if err := os.Symlink(r.nodeBin, filepath.Join(sb.bin, "node")); err != nil {
		_ = os.RemoveAll(root)
		return nil, err
	}
	return sb, nil
}

func (sb *sandbox) close() { _ = os.RemoveAll(sb.root) }

// run executes the TS CLI inside the sandbox with a controlled environment.
func (r *recorder) run(sb *sandbox, args []string) (cliResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.nodeBin, append([]string{filepath.Join(r.tsDir, "dist", "cli.mjs")}, args...)...)
	cmd.Env = []string{"PATH=" + sb.bin, "HOME=" + sb.home, "NO_COLOR=1", "TZ=UTC", "LC_ALL=C"}
	cmd.Dir = sb.project
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return cliResult{}, fmt.Errorf("agent-config %s: %w", strings.Join(args, " "), ctx.Err())
	}
	res := cliResult{stdout: stdout.String(), stderr: stderr.String()}
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.code = exitErr.ExitCode()
	default:
		return cliResult{}, err
	}
	return res, nil
}

// checkCoverage verifies the TS catalog matches Items().
func (r *recorder) checkCoverage() error {
	sb, err := r.newSandbox()
	if err != nil {
		return err
	}
	defer sb.close()
	res, err := r.run(sb, []string{"catalog", "--json"})
	if err != nil {
		return err
	}
	var cat struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(res.stdout), &cat); err != nil {
		return fmt.Errorf("catalog --json: %w", err)
	}
	have := map[string]bool{}
	for _, it := range cat.Items {
		have[it.ID] = true
	}
	want := map[string]bool{}
	var missing, extra []string
	for _, it := range Items() {
		want[it] = true
		if !have[it] {
			missing = append(missing, it)
		}
	}
	for id := range have {
		if !want[id] {
			extra = append(extra, id)
		}
	}
	slices.Sort(extra)
	if len(missing) > 0 || len(extra) > 0 {
		return fmt.Errorf("catalog items differ from matrix: missing from catalog %v, not in matrix %v", missing, extra)
	}
	return nil
}

func (r *recorder) putBlob(content string) (string, error) {
	sum := sha256Hex([]byte(content))
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.blobs[sum] {
		return sum, nil
	}
	if err := os.WriteFile(filepath.Join(r.out, "_blobs", sum), []byte(content), 0o644); err != nil {
		return "", err
	}
	r.blobs[sum] = true
	return sum, nil
}

// seedPath resolves a "HOME/rel" or "PROJECT/rel" key inside the sandbox.
func (sb *sandbox) seedPath(key string) (string, error) {
	var base string
	switch {
	case strings.HasPrefix(key, "HOME/"):
		base = sb.home
	case strings.HasPrefix(key, "PROJECT/"):
		base = sb.project
	default:
		return "", fmt.Errorf("bad seed key %q", key)
	}
	return filepath.Join(base, filepath.FromSlash(key[strings.Index(key, "/")+1:])), nil
}

func writeSeed(sb *sandbox, seed map[string]string) error {
	for key, content := range seed {
		p, err := sb.seedPath(key)
		if err != nil {
			return err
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

func (r *recorder) recordScenario(sc Scenario) error {
	sb, err := r.newSandbox()
	if err != nil {
		return err
	}
	defer sb.close()
	norm := NewNormalizer(sb.root, r.tsDir, r.nodeBin, r.tsVersion, r.nodeVersion)
	if err := writeSeed(sb, sc.Seed); err != nil {
		return err
	}
	scDir := filepath.Join(r.out, sc.Name)
	if err := writeScenarioJSON(scDir, sc); err != nil {
		return err
	}

	var projectArgs []string
	if sc.Project {
		projectArgs = []string{"--project", sb.project}
	}
	install := []string{"install", sc.Item}
	install = append(install, projectArgs...)
	for _, rt := range sc.Runtimes {
		install = append(install, "--runtime", rt)
	}
	install = append(install, sc.Settings...)
	install = append(install, "--yes")
	uninstall := append(append([]string{"uninstall", sc.Item}, projectArgs...), "--yes")

	step := func(name string, args []string, tree bool) (cliResult, error) {
		var res cliResult
		if args != nil {
			if res, err = r.run(sb, args); err != nil {
				return res, fmt.Errorf("%s: %w", name, err)
			}
		}
		return res, r.writeStep(filepath.Join(scDir, name), sb, norm, args, res, tree)
	}

	var apply, reapply cliResult
	for _, gs := range goldenSteps {
		var args []string
		switch gs.name {
		case "00-seed":
			if len(sc.Seed) == 0 {
				continue
			}
		case "01-apply":
			args = install
		case "02-reapply":
			args = append(slices.Clone(install), "--json")
		case "03-status":
			args = []string{"status"}
		case "04-status-json", "09-status-after":
			args = []string{"status", "--json"}
		case "05-doctor":
			args = []string{"doctor"}
		case "06-doctor-json":
			args = []string{"doctor", "--json"}
		case "07-catalog-json":
			args = []string{"catalog", "--json"}
		case "08-uninstall":
			args = uninstall
		default:
			return fmt.Errorf("unknown step %s", gs.name)
		}
		res, err := step(gs.name, args, gs.tree)
		if err != nil {
			return err
		}
		switch gs.name {
		case "01-apply":
			apply = res
		case "02-reapply":
			reapply = res
			if apply.code == 0 {
				if err := checkReapply(reapply.stdout); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// checkReapply fails unless every planned action of the idempotent re-run is a no-op.
func checkReapply(stdout string) error {
	var out struct {
		Plan []json.RawMessage `json:"plan"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		return fmt.Errorf("re-apply: stdout is not JSON: %w", err)
	}
	if len(out.Plan) == 0 {
		return errors.New("re-apply: plan is missing or empty")
	}
	var bad []string
	for _, raw := range out.Plan {
		var e struct {
			Action string `json:"action"`
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return fmt.Errorf("re-apply: bad plan entry: %w", err)
		}
		if e.Action != "unchanged" && e.Action != "skip" {
			bad = append(bad, string(raw))
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("re-apply is not idempotent, offending entries: %s", strings.Join(bad, "; "))
	}
	return nil
}

func writeScenarioJSON(dir string, sc Scenario) error {
	seed := make([]string, 0, len(sc.Seed))
	for k := range sc.Seed {
		seed = append(seed, k)
	}
	slices.Sort(seed)
	data, err := json.MarshalIndent(struct {
		Name     string   `json:"name"`
		Item     string   `json:"item"`
		Scope    string   `json:"scope"`
		Runtimes []string `json:"runtimes"`
		Settings []string `json:"settings"`
		Seed     []string `json:"seed"`
	}{sc.Name, sc.Item, scopeName(sc.Project), orEmpty(sc.Runtimes), orEmpty(sc.Settings), seed}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "scenario.json"), append(data, '\n'), 0o644)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

type treeEntry struct {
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
func (sb *sandbox) hostBackupAncestor(rel string) bool {
	rest, ok := strings.CutPrefix(rel, backupsDir)
	if !ok {
		return false
	}
	_, mirrored, ok := strings.Cut(rest, "/")
	if !ok {
		return false
	}
	roots := []string{sb.root}
	if real, err := filepath.EvalSymlinks(sb.root); err == nil {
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

// snapshot lists every entry under the sandbox home and project directories.
func (sb *sandbox) snapshot() ([]treeEntry, error) {
	var entries []treeEntry
	for _, base := range []struct{ prefix, dir string }{{"HOME", sb.home}, {"PROJECT", sb.project}} {
		err := filepath.WalkDir(base.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == base.dir {
				return nil
			}
			rel, _ := filepath.Rel(base.dir, p)
			e := treeEntry{path: base.prefix + "/" + filepath.ToSlash(rel)}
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
				if base.prefix == "HOME" && sb.hostBackupAncestor(filepath.ToSlash(rel)) {
					// The host temp directories above the sandbox, mirrored inside a backup
					// directory, differ per machine; their descendants are still recorded.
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

func (r *recorder) writeStep(dir string, sb *sandbox, norm *Normalizer, args []string, res cliResult, tree bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	write := func(name, content string) error {
		return os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)
	}
	var entries []treeEntry
	if tree {
		var err error
		if entries, err = sb.snapshot(); err != nil {
			return err
		}
	}
	// Register this step's backup stamps in time order before any text is normalised.
	texts := []string{res.stdout, res.stderr}
	for _, e := range entries {
		texts = append(texts, e.path, e.target, string(e.raw))
	}
	norm.LearnStamps(texts...)
	for _, e := range entries {
		if e.kind == "file" {
			norm.Learn(e.raw)
		}
	}
	if args != nil {
		for name, content := range map[string]string{
			"cmd":       norm.Text("agent-config "+strings.Join(args, " ")) + "\n",
			"stdout":    norm.Text(res.stdout),
			"stderr":    norm.Text(res.stderr),
			"exit_code": fmt.Sprintf("%d\n", res.code),
		} {
			if err := write(name, content); err != nil {
				return err
			}
		}
	}
	if !tree {
		return nil
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		path := norm.Text(e.path)
		switch e.kind {
		case "dir":
			lines = append(lines, path+"/\tdir")
		case "symlink":
			lines = append(lines, path+"\tsymlink\t"+norm.Text(e.target))
		default:
			sum, err := r.putBlob(norm.Text(string(e.raw)))
			if err != nil {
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
	// Stamp directories made by one command share a token, so their lines can repeat.
	lines = slices.Compact(lines)
	treeText := strings.Join(lines, "\n")
	if len(lines) > 0 {
		treeText += "\n"
	}
	if err := write("tree.txt", treeText); err != nil {
		return err
	}
	for name, rel := range map[string]string{
		"config.json":   filepath.Join(".config", "agent-config", "config.json"),
		"manifest.json": filepath.Join(".local", "state", "agent-config", "manifest.json"),
	} {
		data, err := os.ReadFile(filepath.Join(sb.home, rel))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err := write(name, norm.Text(string(data))); err != nil {
			return err
		}
	}
	return nil
}
