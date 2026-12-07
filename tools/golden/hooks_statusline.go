package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

// statuslineScript is the status line the base goldens recorded (statusline-user-claude),
// relative to the repository root. It must equal assets/statusline.sh of the TS checkout.
const statuslineScript = "testdata/golden/base/_blobs/1dd20920b8e0c14fc160ec359bf65b76c19cfcda029b69975dc4065459485f92"

// statuslineEnv is the environment of every status line run, PATH aside.
var statuslineEnv = map[string]string{
	"HOME": hookfixtures.Placeholder + "/home", "LC_ALL": "C", "TZ": "UTC",
}

// slSeed is one sandbox path a status line case starts with.
type slSeed struct {
	path, content, git string
	dir                bool
}

func slFile(path, content string) slSeed { return slSeed{path: path, content: content} }
func slDir(path string) slSeed           { return slSeed{path: path, dir: true} }
func slGit(path, branch string) slSeed   { return slSeed{path: path, git: branch} }

// statuslineCase is one status line input; stdin and cwd may use the sandbox placeholder.
type statuslineCase struct {
	name, note, stdin, cwd string
	seed                   []slSeed
}

const (
	slRepo  = hookfixtures.Placeholder + "/project/repo"
	slPlain = hookfixtures.Placeholder + "/project/plain"
	slProj  = hookfixtures.Placeholder + "/project"
)

// slInput builds a Claude Code status line JSON input from its parts; empty parts are left out.
func slInput(dir, cwd, model, ctx, five, week string) string {
	var parts []string
	if dir != "" {
		parts = append(parts, fmt.Sprintf(`"workspace":{"current_dir":%q}`, dir))
	}
	if cwd != "" {
		parts = append(parts, fmt.Sprintf(`"cwd":%q`, cwd))
	}
	if model != "" {
		parts = append(parts, fmt.Sprintf(`"model":{"id":"claude-x","display_name":%q}`, model))
	}
	if ctx != "" {
		parts = append(parts, fmt.Sprintf(`"context_window":{"used_percentage":%s}`, ctx))
	}
	var limits []string
	if five != "" {
		limits = append(limits, fmt.Sprintf(`"five_hour":{"used_percentage":%s}`, five))
	}
	if week != "" {
		limits = append(limits, fmt.Sprintf(`"seven_day":{"used_percentage":%s}`, week))
	}
	if len(limits) > 0 {
		parts = append(parts, `"rate_limits":{`+strings.Join(limits, ",")+`}`)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

var cleanRepo = []slSeed{slGit("project/repo", "main")}

// statuslineCases are the recorded status line inputs: every field present and absent,
// git and plain directories, the cwd and $PWD fallbacks, and printf rounding.
var statuslineCases = []statuslineCase{
	{"full-clean-repo", "every field, clean git repository", slInput(slRepo, "", "Opus 5.5", "42.4", "12.5", "80.6"), slProj, cleanRepo},
	{"full-dirty-repo", "untracked file marks the branch dirty", slInput(slRepo, "", "Opus 5.5", "42.4", "12.5", "80.6"), slProj,
		[]slSeed{slGit("project/repo", "main"), slFile("project/repo/new.txt", "x\n")}},
	{"branch-with-slash", "branch name with a slash", slInput(slRepo, "", "Sonnet 5.5", "", "", ""), slProj, []slSeed{slGit("project/repo", "feat/x")}},
	{"plain-dir", "directory that is not a git repository", slInput(slPlain, "", "Opus 5.5", "5", "", ""), slProj, []slSeed{slDir("project/plain")}},
	{"dir-with-spaces", "directory name with spaces", slInput(hookfixtures.Placeholder+"/project/my dir", "", "Opus 5.5", "", "", ""), slProj, []slSeed{slDir("project/my dir")}},
	{"missing-dir", "workspace directory that does not exist", slInput(hookfixtures.Placeholder+"/project/gone", "", "Opus 5.5", "", "", ""), slProj, nil},
	{"cwd-fallback", "no workspace: the cwd field names the directory", slInput("", slRepo, "Opus 5.5", "10", "", ""), slProj, cleanRepo},
	{"empty-workspace-dir", "empty workspace.current_dir falls back to cwd", `{"workspace":{"current_dir":""},"cwd":"` + slRepo + `"}`, slProj, cleanRepo},
	{"pwd-fallback", "no directory at all: basename of $PWD", slInput("", "", "Opus 5.5", "", "", ""), slRepo, cleanRepo},
	{"empty-object", "{} prints only the prompt and $PWD", `{}`, slProj, nil},
	{"empty-stdin", "no input at all", "", slProj, nil},
	{"invalid-json", "input that is not JSON", "not json", slProj, nil},
	{"null-fields", "null values count as absent", `{"workspace":{"current_dir":null},"cwd":null,"model":{"display_name":null},"context_window":{"used_percentage":null},"rate_limits":{"five_hour":{"used_percentage":null},"seven_day":{"used_percentage":null}}}`, slProj, nil},
	{"only-model", "model only", slInput("", "", "Haiku 5.5", "", "", ""), slProj, nil},
	{"only-context", "context only", slInput("", "", "", "73.2", "", ""), slProj, nil},
	{"only-five-hour", "five hour limit only", slInput("", "", "", "", "33.3", ""), slProj, nil},
	{"only-seven-day", "seven day limit only: no leading space", slInput("", "", "", "", "", "66.6"), slProj, nil},
	{"round-halves-low", "printf %.0f on .5 values", slInput("", "", "Opus 5.5", "0.5", "1.5", "2.5"), slProj, nil},
	{"round-halves-high", "printf %.0f on larger .5 values", slInput("", "", "Opus 5.5", "99.5", "50.5", "3.5"), slProj, nil},
	{"integers-and-zero", "zero is present, not absent", slInput("", "", "Opus 5.5", "0", "0", "100"), slProj, nil},
	{"many-decimals", "long fractions", slInput("", "", "Opus 5.5", "12.3456", "0.0001", "99.999"), slProj, nil},
	{"string-numbers", "percentages given as strings", `{"model":{"display_name":"Opus 5.5"},"context_window":{"used_percentage":"33.3"},"rate_limits":{"five_hour":{"used_percentage":"7"}}}`, slProj, nil},
	{"unicode-model", "display name with spaces and unicode", slInput("", "", "Opus 5.5 (1M context) ✓", "", "", ""), slProj, nil},
	{"false-model", "false display name counts as absent", `{"model":{"display_name":false}}`, slProj, nil},
	{"nested-wrong-type", "rate_limits as a string", `{"rate_limits":"none","model":{"display_name":"Opus 5.5"}}`, slProj, nil},
}

func (r *hookRecorder) recordStatusline() error {
	script := filepath.Join(r.root, filepath.FromSlash(statuslineScript))
	data, err := os.ReadFile(script)
	if err != nil {
		return err
	}
	asset, err := os.ReadFile(filepath.Join(r.tsDir, "assets", "statusline.sh"))
	if err != nil {
		return err
	}
	if sum := sha256Hex(data); sum != filepath.Base(statuslineScript) || sum != sha256Hex(asset) {
		return fmt.Errorf("%s (sha256 %s) is not assets/statusline.sh of %s (sha256 %s)", statuslineScript, sum, r.tsRef, sha256Hex(asset))
	}
	tools := map[string]string{"git": r.gitBin}
	for _, name := range []string{"jq", "basename", "cat"} {
		p, err := lookTool("", name)
		if err != nil {
			return err
		}
		tools[name] = p
	}
	r.tools = tools
	suite := hookfixtures.StatuslineSuite{Script: statuslineScript}
	for _, sc := range statuslineCases {
		c, err := r.recordStatuslineCase(sc, script, tools)
		if err != nil {
			return fmt.Errorf("%s: %w", sc.name, err)
		}
		suite.Cases = append(suite.Cases, c)
		r.use(c.Tree)
	}
	r.counts[hookfixtures.StatuslineName] = len(suite.Cases)
	if err := r.writeChecked(hookfixtures.StatuslineName+".json", suite, ""); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(r.log, "recorded %d status line cases\n", len(suite.Cases))
	return nil
}

func (r *hookRecorder) recordStatuslineCase(sc statuslineCase, script string, tools map[string]string) (hookfixtures.StatuslineCase, error) {
	sb, err := hookSandbox(tools)
	if err != nil {
		return hookfixtures.StatuslineCase{}, err
	}
	defer func() { _ = os.RemoveAll(sb) }()
	var entries []hookfixtures.Entry
	for _, s := range sc.seed {
		e := hookfixtures.Entry{Path: s.path, Dir: s.dir, Git: s.git}
		if !s.dir && s.git == "" {
			sum, err := r.w.putBlob([]byte(s.content))
			if err != nil {
				return hookfixtures.StatuslineCase{}, err
			}
			e.Blob = sum
		}
		entries = append(entries, e)
	}
	tree, err := r.w.putTree(entries)
	if err != nil {
		return hookfixtures.StatuslineCase{}, err
	}
	if err := hookfixtures.Materialize(r.w.out, tree, sb); err != nil {
		return hookfixtures.StatuslineCase{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), statuslineTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.bashBin, script)
	cmd.Dir = hookfixtures.Expand(sc.cwd, sb)
	cmd.Env = append([]string{"PATH=" + filepath.Join(sb, "bin")}, hookfixtures.ExpandEnv(statuslineEnv, sb)...)
	cmd.Stdin = strings.NewReader(hookfixtures.Expand(sc.stdin, sb))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	code := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || ctx.Err() != nil {
			return hookfixtures.StatuslineCase{}, fmt.Errorf("bash %s: %w", script, err)
		}
		code = exitErr.ExitCode()
	}
	norm := newNormalizer(sb, r.tsDir)
	return hookfixtures.StatuslineCase{
		Name: sc.name, Note: sc.note, Stdin: sc.stdin, Env: statuslineEnv, Cwd: sc.cwd, Tree: tree,
		Stdout: norm.apply(stdout.String()), Stderr: norm.apply(stderr.String()), ExitCode: code,
	}, nil
}
