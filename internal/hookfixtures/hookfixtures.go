// Package hookfixtures loads the hook and status line fixtures under
// testdata/hooks, recorded once from the pinned TypeScript agent-config v0.26.0
// (testdata/hooks/README.md). The recorder was removed at the cutover (RIG-76),
// so the fixtures are frozen. They are the parity oracle for the Go ports of
// read-guard, commit-guard, brief-guard, planning-guard, shell-split and the
// status line.
//
// Every recorded path inside the sandbox is written as Placeholder; Expand,
// ExpandEnv and Sandbox turn a case back into something runnable.
package hookfixtures

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Placeholder stands for the sandbox root in every recorded string, file and symlink.
const Placeholder = "{sandbox}"

// TSPlaceholder stands for the TypeScript checkout the hooks ran from (spawn argv only).
const TSPlaceholder = "{ts}"

// Case kinds.
const (
	// KindCall is a call the TS test made into an exported function of an asset module.
	KindCall = "call"
	// KindSpawn is a hook script the TS test ran as a child process.
	KindSpawn = "spawn"
)

// suites lists the hook test suites in recording order; each is <name>.json.
var suites = []string{"read-guard", "commit-guard", "brief-guard", "planning-guard", "shell-split"}

// Suites returns the hook suite names in recording order.
func Suites() []string { return slices.Clone(suites) }

// StatuslineName is the status line suite name and the base name of its file.
const StatuslineName = "statusline"

// Source pins what the fixtures were recorded from. It is source.json.
type Source struct {
	// TSRef is the agent-config release tag (tools/golden/TS_REF).
	TSRef string `json:"ts_ref"`
	// TSCommit is the commit the tag peels to.
	TSCommit string `json:"ts_commit"`
	// Node is the node version that ran the tests and hooks.
	Node string `json:"node"`
	// Tools holds the first --version line of bash, jq and git, which ran the status line.
	Tools map[string]string `json:"tools"`
	// Assets maps each assets/ file to its sha256.
	Assets map[string]string `json:"assets"`
	// StatuslineScript is the recorded status line script, relative to the repository root.
	StatuslineScript string `json:"statusline_script"`
	// Cases maps each suite (and "statusline") to its case count.
	Cases map[string]int `json:"cases"`
}

// Suite is one TS test file's recorded cases. It is <name>.json.
type Suite struct {
	Name string `json:"name"`
	// Test is the TS test file, relative to the TS checkout.
	Test string `json:"test"`
	// Asset is the hook script under test, relative to the TS checkout.
	Asset string `json:"asset"`
	Cases []Case `json:"cases"`
}

// Case is one recorded call or hook run, in the order the TS test made it.
type Case struct {
	// Name is "<seq>-<func>" or "<seq>-spawn", unique within the suite.
	Name string `json:"name"`
	// Test is the vitest name path, "describe > test".
	Test string `json:"test"`
	// Src is the outermost line of the TS test file on the call stack: the assertion.
	Src string `json:"src"`
	// Via lists inner test-file lines (helpers) the call went through.
	Via []string `json:"via,omitempty"`
	// Assert is the TS statement at Src, verbatim (trimmed lines).
	Assert string `json:"assert"`
	// Kind is KindCall or KindSpawn.
	Kind string `json:"kind"`

	// Asset is the module file the call went to (KindCall).
	Asset string `json:"asset,omitempty"`
	// Func is the exported function called (KindCall).
	Func string `json:"func,omitempty"`
	// Args are the call arguments; non-JSON values are tagged objects such as
	// {"$undefined":true} or {"$function":"name"} (KindCall).
	Args json.RawMessage `json:"args,omitempty"`
	// Result is the return value, tagged like Args; absent when the call threw.
	Result json.RawMessage `json:"result,omitempty"`
	// Throws is the error message when the call threw.
	Throws string `json:"throws,omitempty"`
	// Cwd and Env are the test process's working directory and environment
	// (PATH left out) at the call (KindCall).
	Cwd string            `json:"cwd,omitempty"`
	Env map[string]string `json:"env,omitempty"`

	// Argv is the spawned command line, "node" first (KindSpawn).
	Argv []string `json:"argv,omitempty"`

	// Tree is the id of the sandbox file tree at the call, "" when empty, pruned to the
	// paths the case names. The recorder reran every Hook against it; trees of cases
	// without a Hook are pruned the same way but were not replay-checked.
	Tree string `json:"tree,omitempty"`
	// Hook is the hook script run for this case: every spawn, and every decide
	// call whose input is plain JSON, replayed with that input on stdin.
	Hook *HookRun `json:"hook,omitempty"`
}

// HookRun is one run of a hook script: stdin and env in, stdout, stderr and exit code out.
// Env is the whole environment except PATH, which was the recorder's own.
type HookRun struct {
	Stdin    string            `json:"stdin"`
	Env      map[string]string `json:"env"`
	Cwd      string            `json:"cwd"`
	Stdout   string            `json:"stdout"`
	Stderr   string            `json:"stderr"`
	ExitCode int               `json:"exit_code"`
}

// IsUndefined reports whether the call returned undefined.
func (c Case) IsUndefined() bool {
	return c.Throws == "" && IsUndefined(c.Result)
}

// IsUndefined reports whether a recorded value is the tagged undefined, in any formatting.
func IsUndefined(raw json.RawMessage) bool {
	var v map[string]any
	return json.Unmarshal(raw, &v) == nil && len(v) == 1 && v["$undefined"] == true
}

// ResultString returns the result when it is a JSON string.
func (c Case) ResultString() (string, bool) {
	var s string
	if len(c.Result) == 0 || json.Unmarshal(c.Result, &s) != nil {
		return "", false
	}
	return s, true
}

// StatuslineSuite is the recorded status line runs. It is statusline.json.
type StatuslineSuite struct {
	// Script is the status line script that was run, relative to the repository root.
	Script string           `json:"script"`
	Cases  []StatuslineCase `json:"cases"`
}

// StatuslineCase is one run of the status line script: `bash <script>` with
// Stdin on stdin, Env (PATH aside) and Cwd, in a sandbox holding Tree.
type StatuslineCase struct {
	Name     string            `json:"name"`
	Note     string            `json:"note"`
	Stdin    string            `json:"stdin"`
	Env      map[string]string `json:"env"`
	Cwd      string            `json:"cwd"`
	Tree     string            `json:"tree,omitempty"`
	Stdout   string            `json:"stdout"`
	Stderr   string            `json:"stderr"`
	ExitCode int               `json:"exit_code"`
}

// Entry is one sandbox path of a recorded tree. Exactly one of Dir, Blob, Link
// or Git describes it; Git is a directory that is a git repository on that branch.
type Entry struct {
	// Path is relative to the sandbox root, slash separated.
	Path string `json:"path"`
	Dir  bool   `json:"dir,omitempty"`
	// Blob is the sha256 of the file content under _blobs.
	Blob string `json:"blob,omitempty"`
	Exec bool   `json:"exec,omitempty"`
	// Link is a symlink target.
	Link string `json:"link,omitempty"`
	// Git is the branch HEAD names; the repository has no commits.
	Git string `json:"git,omitempty"`
}

// Dir returns <repo>/testdata/hooks, found by walking up from the working directory to go.mod.
func Dir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "testdata", "hooks"), nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("hookfixtures: go.mod not found above the working directory")
		}
		dir = parent
	}
}

func readJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// LoadSource reads source.json.
func LoadSource(dir string) (Source, error) {
	var s Source
	return s, readJSON(filepath.Join(dir, "source.json"), &s)
}

// Load reads one hook suite, such as "read-guard".
func Load(dir, name string) (Suite, error) {
	if !slices.Contains(suites, name) {
		return Suite{}, fmt.Errorf("hookfixtures: unknown suite %q (want one of %s)", name, strings.Join(suites, ", "))
	}
	var s Suite
	return s, readJSON(filepath.Join(dir, name+".json"), &s)
}

// LoadStatusline reads statusline.json.
func LoadStatusline(dir string) (StatuslineSuite, error) {
	var s StatuslineSuite
	return s, readJSON(filepath.Join(dir, StatuslineName+".json"), &s)
}

// LoadTree reads _trees/<id>.json; the empty id is the empty tree.
func LoadTree(dir, id string) ([]Entry, error) {
	if id == "" {
		return nil, nil
	}
	var entries []Entry
	return entries, readJSON(filepath.Join(dir, "_trees", id+".json"), &entries)
}

// LoadBlob reads _blobs/<sha256> and checks its hash.
func LoadBlob(dir, sum string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(dir, "_blobs", sum))
	if err != nil {
		return nil, err
	}
	if got := hashOf(data); got != sum {
		return nil, fmt.Errorf("hookfixtures: blob %s hashes to %s", sum, got)
	}
	return data, nil
}

func hashOf(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Expand replaces Placeholder with the sandbox root, written with forward slashes: the
// recorded strings join it with "/" and many are JSON text, where a Windows "C:\Users"
// would be an invalid escape. Windows accepts "C:/Users/..." as the same path.
func Expand(s, sandbox string) string {
	return strings.ReplaceAll(s, Placeholder, filepath.ToSlash(sandbox))
}

// ExpandEnv returns env as sorted KEY=VALUE pairs with Placeholder expanded.
func ExpandEnv(env map[string]string, sandbox string) []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+Expand(v, sandbox))
	}
	slices.Sort(out)
	return out
}

// Materialize writes tree id under the sandbox root, expanding Placeholder in
// file contents and symlink targets. Git entries run `git init -q -b <branch>`
// without templates, so git must be on PATH.
func Materialize(dir, id, sandbox string) error {
	entries, err := LoadTree(dir, id)
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(sandbox, filepath.FromSlash(e.Path))
		switch {
		case e.Git != "":
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
			cmd := exec.Command("git", "-c", "init.templateDir=", "init", "-q", "-b", e.Git, path)
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("git init %s: %w: %s", e.Path, err, out)
			}
		case e.Dir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case e.Link != "":
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(Expand(e.Link, sandbox), path); err != nil {
				return err
			}
		default:
			data, err := LoadBlob(dir, e.Blob)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if e.Exec {
				mode = 0o755
			}
			if err := os.WriteFile(path, []byte(Expand(string(data), sandbox)), mode); err != nil {
				return err
			}
		}
	}
	return nil
}

// Sandbox makes a fresh sandbox root (symlinks resolved) with home, tmp and
// project directories, writes tree id into it and returns the root.
func Sandbox(t testing.TB, dir, id string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"home", "tmp", "project"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := Materialize(dir, id, root); err != nil {
		t.Fatal(err)
	}
	return root
}
