package hookcmd

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
)

// shell returns the absolute path of sh or bash, skipping the test when it is missing.
func shell(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("%s not found", name)
	}
	return path
}

func writeExec(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fakeAgi is an agi that names its channel, echoes its arguments and one stdin line, and
// exits 3.
func fakeAgi(channel string) string {
	return "#!/bin/sh\necho \"" + channel + " $*\"\nread line\necho \"stdin=$line\"\nexit 3\n"
}

type result struct {
	stdout, stderr string
	code           int
}

// run starts argv with only PATH set, feeding stdin.
func run(t *testing.T, pathEnv string, stdin string, argv ...string) result {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = []string{"PATH=" + pathEnv}
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("%v: %v", argv, err)
	}
	return result{out.String(), errb.String(), code}
}

// invocations runs the shim as `sh shim`, `bash shim` and directly.
func invocations(t *testing.T, shim string) map[string][]string {
	t.Helper()
	return map[string][]string{
		"sh":     {shell(t, "sh"), shim, "hook", "x"},
		"bash":   {shell(t, "bash"), shim, "hook", "x"},
		"direct": {shim, "hook", "x"},
	}
}

func TestShimChannelSwitch(t *testing.T) {
	root := t.TempDir()
	brew, aur, local := filepath.Join(root, "brew", "bin"), filepath.Join(root, "aur", "bin"), filepath.Join(root, "local", "bin")
	shim := filepath.Join(root, "data", "bin", "agi")
	script := ShimScript(shim, []string{brew, aur, local})
	writeExec(t, shim, script)
	for name, argv := range invocations(t, shim) {
		t.Run(name, func(t *testing.T) {
			check := func(channel string) {
				t.Helper()
				r := run(t, "/nonexistent", "hello\n", argv...)
				want := channel + " hook x\nstdin=hello\n"
				if r.stdout != want || r.code != 3 {
					t.Errorf("%s: stdout %q code %d, want %q 3", channel, r.stdout, r.code, want)
				}
			}
			writeExec(t, filepath.Join(brew, "agi"), fakeAgi("brew"))
			check("brew")
			if err := os.MkdirAll(local, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(brew, "agi"), filepath.Join(local, "agi")); err != nil {
				t.Fatal(err)
			}
			writeExec(t, filepath.Join(local, "agi"), fakeAgi("local"))
			check("local")
			writeExec(t, filepath.Join(aur, "agi"), fakeAgi("aur"))
			check("aur") // binDirs order: aur before local
			for _, d := range []string{aur, local} {
				os.Remove(filepath.Join(d, "agi"))
			}
			r := run(t, "/nonexistent", "", argv...)
			if r.code != 2 || !strings.Contains(r.stderr, InstallCommand) || !strings.Contains(r.stderr, InstallURL) || r.stdout != "" {
				t.Errorf("none: %+v", r)
			}
			if got, _ := os.ReadFile(shim); string(got) != script {
				t.Error("shim bytes changed")
			}
		})
	}
}

func TestShimPathBeatsBinDirs(t *testing.T) {
	root := t.TempDir()
	onPath, bin := filepath.Join(root, "path"), filepath.Join(root, "bin")
	shim := filepath.Join(root, "data", "bin", "agi")
	writeExec(t, shim, ShimScript(shim, []string{bin}))
	writeExec(t, filepath.Join(onPath, "agi"), fakeAgi("path"))
	writeExec(t, filepath.Join(bin, "agi"), fakeAgi("bin"))
	// An empty entry and a missing dir come first and are skipped.
	pathEnv := ":" + filepath.Join(root, "nope") + ":" + onPath
	for name, argv := range invocations(t, shim) {
		t.Run(name, func(t *testing.T) {
			if r := run(t, pathEnv, "x\n", argv...); r.stdout != "path hook x\nstdin=x\n" || r.code != 3 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestShimSkipsItself(t *testing.T) {
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	shimDir := filepath.Join(root, "data", "bin")
	shim := filepath.Join(shimDir, "agi")
	writeExec(t, shim, ShimScript(shim, []string{bin}))
	// The shim's own dir is first on PATH: it must not exec itself.
	pathEnv := shimDir
	for name, argv := range invocations(t, shim) {
		t.Run(name, func(t *testing.T) {
			if r := run(t, pathEnv, "", argv...); r.code != 2 || !strings.Contains(r.stderr, InstallCommand) {
				t.Errorf("no agi: %+v", r)
			}
			writeExec(t, filepath.Join(bin, "agi"), fakeAgi("bin"))
			defer os.Remove(filepath.Join(bin, "agi"))
			if r := run(t, pathEnv, "s\n", argv...); r.stdout != "bin hook x\nstdin=s\n" || r.code != 3 {
				t.Errorf("with agi: %+v", r)
			}
		})
	}
}

func TestShimQuotesPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "it's here")
	shim := filepath.Join(dir, "agi")
	bin := filepath.Join(root, "b'in")
	writeExec(t, shim, ShimScript(shim, []string{bin}))
	writeExec(t, filepath.Join(bin, "agi"), fakeAgi("quoted"))
	for name, argv := range invocations(t, shim) {
		t.Run(name, func(t *testing.T) {
			if r := run(t, dir, "q\n", argv...); r.stdout != "quoted hook x\nstdin=q\n" || r.code != 3 {
				t.Errorf("%+v", r)
			}
		})
	}
}

func TestShimScriptIsFixed(t *testing.T) {
	a := ShimScript("/s/agi", []string{"/a", "/b"})
	if a != ShimScript("/s/agi", []string{"/a", "/b"}) {
		t.Error("not deterministic")
	}
	for _, bad := range []string{"which", "command -v"} {
		if strings.Contains(a, bad) {
			t.Errorf("script uses %q", bad)
		}
	}
}

func TestShimOp(t *testing.T) {
	p, _, _ := testEnv(t)
	op, err := ShimOp(p)
	if err != nil {
		t.Fatal(err)
	}
	if op.Kind != manifest.KindFile || !op.Executable || op.Path != ShimPath(p) || op.Component != "hook-shim" || op.Item != ShimItem {
		t.Errorf("op = %+v", op)
	}
	if op.Content != ShimScript(ShimPath(p), DefaultBinDirs(p)) {
		t.Error("content is not the default shim")
	}
	defer func(old string) { goos = old }(goos)
	goos = "windows"
	if _, err := ShimOp(p); !errors.Is(err, ErrWindowsShim) {
		t.Errorf("windows err = %v", err)
	}
}

// blocked models Claude Code's documented exec-form rule: a failure is a start error or an
// exit other than 0 or 2; exit 2 blocks, and so does a failure when onFailure is "block".
func blocked(onFailure string, startErr bool, exit int) bool {
	failure := startErr || (exit != 0 && exit != 2)
	return exit == 2 && !startErr || (failure && onFailure == "block")
}

func TestProjectFailsClosed(t *testing.T) {
	p, _, home := testEnv(t)
	guard := Hook{Runtime: "claude", Settings: filepath.Join(home, "s.json"), Event: "PreToolUse", Name: "x", Scope: ScopeProject}.Op(p)
	after := Hook{Runtime: "claude", Settings: filepath.Join(home, "s.json"), Event: "PostToolUse", Name: "x", Scope: ScopeProject}.Op(p)
	if guard.OnFailure != "block" || after.OnFailure != "" {
		t.Fatalf("onFailure = %q, %q", guard.OnFailure, after.OnFailure)
	}
	sh, bash := shell(t, "sh"), shell(t, "bash")
	withAgi, without := t.TempDir(), t.TempDir()
	writeExec(t, filepath.Join(withAgi, "agi"), "#!/bin/sh\nexit 0\n")
	script := `"$0" "$@"`

	type launch struct {
		name string
		argv []string
	}
	launches := []launch{
		{"sh", []string{sh, "-c", script, guard.Command, "hook", "x"}},
		{"bash", []string{bash, "-c", script, guard.Command, "hook", "x"}},
		{"direct", []string{guard.Command, "hook", "x"}},
	}
	// start runs the launch with PATH set to pathEnv and reports a start error or exit code.
	start := func(l launch, pathEnv string) (bool, int) {
		t.Setenv("PATH", pathEnv)
		cmd := exec.Command(l.argv[0], l.argv[1:]...)
		cmd.Env = []string{"PATH=" + pathEnv}
		err := cmd.Run()
		var ee *exec.ExitError
		switch {
		case errors.As(err, &ee):
			return false, ee.ExitCode()
		case err != nil:
			return true, 0
		}
		return false, 0
	}
	for _, l := range launches {
		t.Run(l.name, func(t *testing.T) {
			startErr, code := start(l, withAgi)
			if startErr || code != 0 || blocked(guard.OnFailure, startErr, code) {
				t.Errorf("agi present: startErr %v code %d", startErr, code)
			}
			startErr, code = start(l, without)
			if l.name == "direct" {
				if !startErr {
					t.Errorf("direct exec without agi started (code %d)", code)
				}
			} else if startErr || code != 127 {
				t.Errorf("%s without agi: startErr %v code %d, want 127", l.name, startErr, code)
			}
			if !blocked(guard.OnFailure, startErr, code) {
				t.Errorf("guard entry not blocked without agi")
			}
			if blocked(after.OnFailure, startErr, code) {
				t.Errorf("entry without onFailure blocked")
			}
		})
	}
}

func hookItem(name string) string { return name + "@user" }

func shimRecord(t *testing.T, e *ops.Engine) *manifest.Record {
	t.Helper()
	m, err := manifest.Load(e.Paths.StatePaths().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	return findShimRecord(ShimPath(e.Paths), m.Records)
}

func uninstallItem(t *testing.T, e *ops.Engine, item string) {
	t.Helper()
	if _, err := e.Uninstall(func(r *manifest.Record) bool { return r.Item != nil && *r.Item == item }, false); err != nil {
		t.Fatal(err)
	}
}

func TestShimLifetime(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	a := userHook(settings, "PreToolUse", "a", hookItem("a")).Op(p)
	b := userHook(settings, "PreToolUse", "b", hookItem("b")).Op(p)
	var plan []ops.Planned
	for _, op := range []manifest.Op{a, b} {
		pl, err := e.PlanOp(op, nil)
		if err != nil {
			t.Fatal(err)
		}
		plan = append(plan, pl)
	}
	plan, err := ReconcilePlan(e, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 3 || plan[2].Op.Item != ShimItem || plan[2].Action != ops.ActionCreate {
		t.Fatalf("plan = %+v", plan)
	}
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	shim := ShimPath(p)
	info, err := os.Stat(shim)
	if err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("shim not written executable: %v", err)
	}

	uninstallItem(t, e, hookItem("a"))
	if res, err := PruneShim(e, false); err != nil || len(res) != 0 {
		t.Fatalf("prune with b left: %v %v", res, err)
	}
	if _, err := os.Stat(shim); err != nil || shimRecord(t, e) == nil {
		t.Fatal("shim removed while b needs it")
	}

	uninstallItem(t, e, hookItem("b"))
	res, err := PruneShim(e, false)
	if err != nil || len(res) != 1 {
		t.Fatalf("prune: %v %v", res, err)
	}
	if _, err := os.Stat(shim); !os.IsNotExist(err) {
		t.Errorf("shim file remains: %v", err)
	}
	if shimRecord(t, e) != nil {
		t.Error("shim record remains")
	}
}

func TestReconcilePlan(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")

	t.Run("project hooks only", func(t *testing.T) {
		pl, err := e.PlanOp(Hook{Runtime: "claude", Settings: settings, Event: "PreToolUse", Name: "g", Scope: ScopeProject}.Op(p), nil)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
		if err != nil || len(plan) != 1 {
			t.Fatalf("plan = %+v, %v", plan, err)
		}
	})

	t.Run("user hook already has the shim", func(t *testing.T) {
		pl, _ := e.PlanOp(userHook(settings, "PreToolUse", "g", hookItem("g")).Op(p), nil)
		op, _ := ShimOp(p)
		sp, _ := e.PlanOp(op, nil)
		plan, err := ReconcilePlan(e, []ops.Planned{pl, sp}, nil)
		if err != nil || len(plan) != 2 {
			t.Fatalf("plan = %+v, %v", plan, err)
		}
	})

	t.Run("removing the last user hook removes the shim", func(t *testing.T) {
		pl, _ := e.PlanOp(userHook(settings, "PreToolUse", "g", hookItem("g")).Op(p), nil)
		plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
		if err != nil || len(plan) != 2 {
			t.Fatalf("plan = %+v, %v", plan, err)
		}
		if _, err := e.ApplyPlan(plan); err != nil {
			t.Fatal(err)
		}
		m, err := manifest.Load(e.Paths.StatePaths().Manifest)
		if err != nil {
			t.Fatal(err)
		}
		var removal []ops.Planned
		for _, r := range m.Records {
			if r.Kind == manifest.KindJSONHook {
				removal = append(removal, ops.PlanRemoval(r))
			}
		}
		plan, err = ReconcilePlan(e, removal, m.Records)
		if err != nil {
			t.Fatal(err)
		}
		last := plan[len(plan)-1]
		if len(plan) != len(removal)+1 || last.Action != ops.ActionRemove || last.Record == nil || last.Record.Path != ShimPath(p) {
			t.Fatalf("plan = %+v", plan)
		}
		// Removing nothing keeps the hooks and so the shim, planned as unchanged.
		kept, err := ReconcilePlan(e, nil, m.Records)
		if err != nil || len(kept) != 1 || kept[0].Op.Item != ShimItem || kept[0].Action != ops.ActionUnchanged {
			t.Fatalf("kept = %+v, %v", kept, err)
		}
	})
}
