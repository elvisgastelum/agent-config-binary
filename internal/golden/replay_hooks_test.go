package golden

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// hooksScenario is the scenario name of the installed-hooks replay: the first segment of its
// difference keys, "hooks-e2e/<suite>/<case>/<user|project>/<stdout|stderr|exit_code>".
const hooksScenario = "hooks-e2e"

// hookInstalls are the installs the replay runs, in order: every Claude Code item that writes
// a hook or status line entry, at user scope, then every one with a project-scope hook.
var hookInstalls = [][]string{
	{"install", "model-ladder", "--runtime", "claude", "--yes"},
	{"install", "statusline", "--runtime", "claude", "--yes"},
	{"install", "commit", "--runtime", "claude", "--yes"},
	{"install", "brief", "--runtime", "claude", "--yes"},
	{"install", "planning", "--runtime", "claude", "--yes"},
	{"install", "commit", "--project", "<PROJECT>", "--runtime", "claude", "--yes"},
	{"install", "brief", "--project", "<PROJECT>", "--runtime", "claude", "--yes"},
	{"install", "planning", "--project", "<PROJECT>", "--runtime", "claude", "--yes"},
}

// wantHookNames are the guards each scope's settings file must run. read-guard (model-ladder)
// has no project-scope install.
var wantHookNames = map[string][]string{
	"user":    {"brief-guard", "commit-guard", "planning-guard", "read-guard"},
	"project": {"brief-guard", "commit-guard", "planning-guard"},
}

// settingsHook is one hooks.<event>[].hooks[] entry of a Claude Code settings file, as install
// wrote it.
type settingsHook struct {
	Event, Matcher string
	Type           string   `json:"type"`
	Command        string   `json:"command"`
	Args           []string `json:"args"`
	OnFailure      string   `json:"onFailure"`
	Shell          *string  `json:"shell"`
}

// readSettings returns the agi hook entries (args ["hook", <name>]) of a settings file by name,
// and its statusLine command ("" when unset).
func readSettings(t *testing.T, file string) (map[string]settingsHook, string) {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Hooks map[string][]struct {
			Matcher string         `json:"matcher"`
			Hooks   []settingsHook `json:"hooks"`
		} `json:"hooks"`
		StatusLine *struct {
			Type    string `json:"type"`
			Command string `json:"command"`
		} `json:"statusLine"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	out := map[string]settingsHook{}
	for event, groups := range doc.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				if len(h.Args) != 2 || h.Args[0] != "hook" {
					continue
				}
				if _, dup := out[h.Args[1]]; dup {
					t.Errorf("%s: hook %s installed twice", file, h.Args[1])
				}
				h.Event, h.Matcher = event, g.Matcher
				out[h.Args[1]] = h
			}
		}
	}
	status := ""
	if doc.StatusLine != nil {
		if doc.StatusLine.Type != "command" {
			t.Errorf("%s: statusLine type %q, want command", file, doc.StatusLine.Type)
		}
		status = doc.StatusLine.Command
	}
	return out, status
}

// lookPathIn resolves an exec-form command the way Claude Code does: a name with a slash is
// used as is, anything else is looked up in pathVar (not this test process's PATH).
func lookPathIn(name, pathVar string) (string, error) {
	if strings.ContainsRune(name, '/') {
		return name, nil
	}
	for _, dir := range filepath.SplitList(pathVar) {
		if dir == "" {
			continue
		}
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}

// hookResult is what one hook process did; StartErr is set when it could not start.
type hookResult struct {
	Stdout, Stderr string
	ExitCode       int
	StartErr       error
}

// runProcess runs argv[0] (already resolved) with argv[1:], exactly env, in cwd, with stdin.
func runProcess(t *testing.T, argv []string, env []string, cwd, stdin string) hookResult {
	t.Helper()
	cmd := &exec.Cmd{Path: argv[0], Args: argv, Env: env, Dir: cwd, Stdin: strings.NewReader(stdin)}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	res := hookResult{Stdout: out.String(), Stderr: errb.String()}
	var exitErr *exec.ExitError
	switch {
	case errors.As(err, &exitErr):
		res.ExitCode = exitErr.ExitCode()
	case err != nil:
		res.StartErr = err
	}
	return res
}

// runExecEntry runs an exec-form hook entry as Claude Code does: command resolved on the hook
// environment's PATH and spawned directly with args, no shell.
func runExecEntry(t *testing.T, h settingsHook, env []string, cwd, stdin string) hookResult {
	t.Helper()
	pathVar := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			pathVar = v
		}
	}
	bin, err := lookPathIn(h.Command, pathVar)
	if err != nil {
		return hookResult{StartErr: err}
	}
	return runProcess(t, append([]string{bin}, h.Args...), env, cwd, stdin)
}

// toolsDir makes a PATH directory holding only git (which planning-guard, the status line and
// fixture trees need), so no agi on the host PATH can answer for the sandboxed one.
func toolsDir(t *testing.T, root string) string {
	t.Helper()
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	dir := filepath.Join(root, "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(git, filepath.Join(dir, "git")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestReplayRealAgiInstalledHooks is the end-to-end replay of epic RIG-3: it runs `agi
// install` for every Claude Code item with a hook or status line entry in a sandboxed HOME and
// project, reads the entries back from the settings files install wrote, puts a real agi where
// the fixed shim looks for it (~/.local/bin, the install.sh channel) and runs each entry the
// way Claude Code would: exec form (command plus args, no shell) for the four guards at user
// scope (the shim) and project scope (agi on PATH), and `sh -c` for the statusLine command.
// Every recorded hook run of testdata/hooks goes through each entry, and stdout (the decision
// JSON), stderr and the exit code are compared with what the TypeScript hook did. Differences
// are listed in testdata/differences/hooks.yaml under hooks-e2e/. Last it checks that both
// scopes fail closed with agi absent.
func TestReplayRealAgiInstalledHooks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows shim is a launcher .exe (RIG-62); this replay runs the POSIX sh shim")
	}
	repo, bin := buildReplayAgi(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := Env{Root: root, Home: filepath.Join(root, "home"), Project: filepath.Join(root, "project"), Bin: filepath.Join(root, "bin")}
	for _, d := range []string{env.Home, env.Project, env.Bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	run := agiRunner(bin)
	for _, args := range hookInstalls {
		args = slices.Clone(args)
		for i, a := range args {
			args[i] = strings.ReplaceAll(a, "<PROJECT>", env.Project)
		}
		res, err := run(env, args)
		if err != nil || res.ExitCode != 0 {
			t.Fatalf("agi %s: exit %d err %v\n%s%s", strings.Join(args, " "), res.ExitCode, err, res.Stdout, res.Stderr)
		}
	}

	// The entries install wrote, checked against the RIG-37 contract (docs/windows.md "Hook
	// shell, entry form and the fixed shim"): exec form at both scopes, no shell, onFailure
	// block on guard events, the fixed shim at user scope and bare agi at project scope.
	p := paths.New(map[string]string{"HOME": env.Home}, paths.Posix(), func() string { return env.Home })
	shim := hookcmd.ShimPath(p)
	entries := map[string]map[string]settingsHook{}
	var statusCmd string
	entries["user"], statusCmd = readSettings(t, filepath.Join(env.Home, ".claude", "settings.json"))
	entries["project"], _ = readSettings(t, filepath.Join(env.Project, ".claude", "settings.json"))
	for scope, want := range wantHookNames {
		var got []string
		for name, h := range entries[scope] {
			got = append(got, name)
			wantCmd := shim
			if scope == "project" {
				wantCmd = hookcmd.ProjectCommand
			}
			if h.Type != "command" || h.Command != wantCmd || h.Shell != nil || h.Event != "PreToolUse" || h.OnFailure != "block" {
				t.Errorf("%s %s entry %+v: want type command, command %q, no shell, PreToolUse with onFailure block", scope, name, h, wantCmd)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Fatalf("%s scope hook entries %v, want %v", scope, got, want)
		}
	}
	if fi, err := os.Stat(shim); err != nil || fi.Mode()&0o111 == 0 {
		t.Fatalf("shim %s is not an executable file: %v", shim, err)
	}
	if want := `"` + shim + `" statusline`; statusCmd != want {
		t.Fatalf("statusLine command %q, want %q", statusCmd, want)
	}

	// A real agi where the shim looks for it: ~/.local/bin, after PATH. Hook PATHs hold only
	// git (and at project scope that same agi), so a host agi cannot answer.
	agiDir := filepath.Join(env.Home, ".local", "bin")
	agi := filepath.Join(agiDir, "agi")
	data, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(agiDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agi, data, 0o755); err != nil {
		t.Fatal(err)
	}
	tools := toolsDir(t, root)
	pathFor := map[string]string{"user": "PATH=" + tools, "project": "PATH=" + agiDir + string(os.PathListSeparator) + tools}

	fixtures, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	var (
		mu    sync.Mutex
		diffs []Difference
	)
	compare := func(prefix string, got hookResult, stdout, stderr string, code int) {
		var ds []Difference
		add := func(file, want, have string) {
			if want != have {
				ds = append(ds, Difference{Key: prefix + "/" + file, Kind: "differs", Golden: want, Produced: have,
					Diff: UnifiedDiff("ts/"+file, "agi/"+file, want, have)})
			}
		}
		add("stdout", stdout, got.Stdout)
		add("stderr", stderr, got.Stderr)
		add("exit_code", strconv.Itoa(code)+"\n", strconv.Itoa(got.ExitCode)+"\n")
		mu.Lock()
		diffs = append(diffs, ds...)
		mu.Unlock()
	}

	t.Run("replay", func(t *testing.T) {
		for _, suite := range []string{"read-guard", "commit-guard", "brief-guard", "planning-guard"} {
			s, err := hookfixtures.Load(fixtures, suite)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, c := range s.Cases {
				if c.Hook == nil {
					continue
				}
				n++
				t.Run(suite+"/"+c.Name, func(t *testing.T) {
					t.Parallel()
					h := c.Hook
					for _, scope := range []string{"user", "project"} {
						entry, ok := entries[scope][suite]
						if !ok {
							continue
						}
						// A fresh tree per run: a guard must not see what the other scope's run left.
						sandbox := hookfixtures.Sandbox(t, fixtures, c.Tree)
						hookEnv := append(hookfixtures.ExpandEnv(h.Env, sandbox), pathFor[scope])
						got := runExecEntry(t, entry, hookEnv, hookfixtures.Expand(h.Cwd, sandbox), hookfixtures.Expand(h.Stdin, sandbox))
						if got.StartErr != nil {
							t.Fatalf("%s %s entry did not start: %v", scope, suite, got.StartErr)
						}
						compare(hooksScenario+"/"+suite+"/"+c.Name+"/"+scope, got,
							hookfixtures.Expand(h.Stdout, sandbox), hookfixtures.Expand(h.Stderr, sandbox), h.ExitCode)
					}
				})
			}
			if n == 0 {
				t.Errorf("no %s hook runs recorded", suite)
			}
		}

		sl, err := hookfixtures.LoadStatusline(fixtures)
		if err != nil {
			t.Fatal(err)
		}
		if len(sl.Cases) == 0 {
			t.Error("no status line runs recorded")
		}
		for _, c := range sl.Cases {
			t.Run("statusline/"+c.Name, func(t *testing.T) {
				t.Parallel()
				sandbox := hookfixtures.Sandbox(t, fixtures, c.Tree)
				// statusLine has no exec form: Claude Code runs the command string with sh -c.
				got := runProcess(t, []string{"/bin/sh", "-c", statusCmd}, append(hookfixtures.ExpandEnv(c.Env, sandbox), pathFor["user"]),
					hookfixtures.Expand(c.Cwd, sandbox), hookfixtures.Expand(c.Stdin, sandbox))
				if got.StartErr != nil {
					t.Fatalf("sh -c %q did not start: %v", statusCmd, got.StartErr)
				}
				compare(hooksScenario+"/statusline/"+c.Name+"/user", got,
					hookfixtures.Expand(c.Stdout, sandbox), hookfixtures.Expand(c.Stderr, sandbox), c.ExitCode)
			})
		}
	})

	entriesList, err := LoadDifferences(filepath.Join(repo, "testdata", "differences"))
	if err != nil {
		t.Fatal(err)
	}
	rep := buildReport(hooksScenario, diffs, entriesList)
	if rep.Err() != nil {
		t.Error(rep.String())
	}
	for _, d := range rep.Differences {
		if d.Entry != nil {
			t.Logf("listed difference %s (%s): %s [decision: %s]", d.Key, d.Kind, d.Entry.Reason, d.Entry.Decision)
		}
	}

	// Fail closed with agi absent. The decision JSON stdin is a guarded call; any will do.
	if err := os.Remove(agi); err != nil {
		t.Fatal(err)
	}
	stdin := `{"tool_name":"Bash","tool_input":{"command":"true"}}`
	cwd := env.Project

	// Project scope: exec form `agi` is not on PATH, so the entry cannot start. That a start
	// failure with onFailure "block" blocks the tool call like exit 2 is Claude Code's behaviour
	// (docs/windows.md, RIG-37 contract) and cannot be executed here: the replay checks the two
	// parts it owns, the entry carries onFailure block and spawning it fails.
	for name, h := range entries["project"] {
		if h.OnFailure != "block" {
			t.Errorf("project %s entry onFailure %q, want block", name, h.OnFailure)
		}
		got := runExecEntry(t, h, []string{"HOME=" + env.Home, pathFor["user"]}, cwd, stdin)
		if !errors.Is(got.StartErr, exec.ErrNotFound) {
			t.Errorf("project %s entry with agi absent: start error %v (exit %d), want %v", name, got.StartErr, got.ExitCode, exec.ErrNotFound)
		}
	}

	// User scope: the shim finds no agi, prints the install line and exits 2, which Claude Code
	// treats as a block. A host agi in one of the shim's fixed bin dirs would answer instead.
	for _, d := range hookcmd.DefaultBinDirs(p)[1:] {
		if _, err := os.Stat(filepath.Join(d, "agi")); err == nil {
			t.Skipf("user-scope and statusLine absent-agi checks skipped: the host has %s/agi, which the shim searches", d)
		}
	}
	wantErr := "agi: not found; install it with: " + hookcmd.InstallCommand + " (" + hookcmd.InstallURL + ")\n"
	for name, h := range entries["user"] {
		got := runExecEntry(t, h, []string{"HOME=" + env.Home, pathFor["user"]}, cwd, stdin)
		if got.StartErr != nil || got.ExitCode != 2 || got.Stdout != "" || got.Stderr != wantErr {
			t.Errorf("user %s entry with agi absent: start %v exit %d stdout %q stderr %q, want exit 2 and %q",
				name, got.StartErr, got.ExitCode, got.Stdout, got.Stderr, wantErr)
		}
	}
	got := runProcess(t, []string{"/bin/sh", "-c", statusCmd}, []string{"HOME=" + env.Home, pathFor["user"]}, cwd, "{}")
	if got.StartErr != nil || got.ExitCode != 2 || got.Stderr != wantErr {
		t.Errorf("statusLine with agi absent: start %v exit %d stderr %q, want exit 2 and %q", got.StartErr, got.ExitCode, got.Stderr, wantErr)
	}
}
