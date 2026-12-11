package cli

import (
	"io/fs"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

// briefGuardEnvVars are the variables brief-guard reads: HOME for `~/`, and the variables the
// recorded commands expand. The in-process replay sets each to its recorded value or ""
// (unset), so the developer's own settings cannot leak in.
var briefGuardEnvVars = []string{"HOME", "XDG_STATE_HOME"}

func briefGuardFixtures(t testing.TB) (string, []hookfixtures.Case) {
	t.Helper()
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, "brief-guard")
	if err != nil {
		t.Fatal(err)
	}
	var cases []hookfixtures.Case
	for _, c := range suite.Cases {
		if c.Hook != nil {
			cases = append(cases, c)
		}
	}
	if len(cases) == 0 {
		t.Fatal("no brief-guard hook runs recorded")
	}
	return dir, cases
}

// treeOf lists every path under root with its size, to show a hook run changed nothing.
func treeOf(t *testing.T, root string) map[string]int64 {
	t.Helper()
	tree := map[string]int64{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		tree[path] = info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func skipBriefGuardGap(t *testing.T, name string) {
	t.Helper()
	if runtime.GOOS == "windows" && hookfixtures.BriefGuardWindowsGaps[name] {
		t.Skip(hookfixtures.BriefGuardWindowsGapReason)
	}
}

// TestHookReplaysBriefGuard runs every recorded brief-guard hook run through `agi hook
// brief-guard` in process (the cobra command) and checks stdout, stderr and the exit code, and
// that the run changed nothing in the sandbox: no preflight, notice or config write.
func TestHookReplaysBriefGuard(t *testing.T) {
	dir, cases := briefGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			skipBriefGuardGap(t, c.Name)
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			for _, k := range briefGuardEnvVars {
				t.Setenv(k, hookfixtures.Expand(h.Env[k], sandbox))
			}
			for _, k := range []string{"XDG_CONFIG_HOME", "XDG_DATA_HOME", "CLAUDE_CONFIG_DIR"} {
				t.Setenv(k, "")
			}
			t.Chdir(hookfixtures.Expand(h.Cwd, sandbox))
			before := treeOf(t, sandbox)
			withStdin(t, hookfixtures.Expand(h.Stdin, sandbox))
			code, out, errs := run("hook", "brief-guard")
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out != want || errs != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errs, h.ExitCode, want, h.Stderr)
			}
			if after := treeOf(t, sandbox); len(after) != len(before) {
				t.Errorf("hook changed the sandbox: %d paths before, %d after", len(before), len(after))
			} else {
				for p, size := range before {
					if after[p] != size {
						t.Errorf("hook changed %s", p)
					}
				}
			}
		})
	}
}

// TestHookBinaryReplaysBriefGuard runs every recorded brief-guard hook run through the built agi
// binary, with the recorded environment and working directory, and checks stdout, stderr and
// the process exit code.
func TestHookBinaryReplaysBriefGuard(t *testing.T) {
	bin := builtAgi(t)
	dir, cases := briefGuardFixtures(t)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			skipBriefGuardGap(t, c.Name)
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			h := c.Hook
			code, out, errs := runAgiHook(t, bin, "brief-guard", hookfixtures.Expand(h.Stdin, sandbox),
				hookfixtures.Expand(h.Cwd, sandbox), hookfixtures.ExpandEnv(h.Env, sandbox))
			if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out != want || errs != h.Stderr {
				t.Errorf("%s: %s\ngot code %d stdout %q stderr %q\nwant code %d stdout %q stderr %q",
					c.Src, c.Assert, code, out, errs, h.ExitCode, want, h.Stderr)
			}
		})
	}
}
