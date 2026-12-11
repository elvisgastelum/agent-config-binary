package planningguard

import (
	"bytes"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// hostOf is the host a recorded run had: its environment (sandbox placeholder expanded) plus
// this process's PATH, which the recording leaves out and git needs, and the process cwd.
func hostOf(env map[string]string, sandbox string) Host {
	return Host{
		Env: func(name string) string { return hookfixtures.Expand(env[name], sandbox) },
		Environ: func() []string {
			return append(hookfixtures.ExpandEnv(env, sandbox), "PATH="+paths.FromOS().Var("PATH"))
		},
		Getwd: os.Getwd,
	}
}

// decodeArgs decodes a recorded argument list after replacing the sandbox placeholder.
func decodeArgs(t *testing.T, raw json.RawMessage, sandbox string) []json.RawMessage {
	t.Helper()
	var args []json.RawMessage
	// The sandbox is a temp path, so it needs no JSON escaping.
	if err := json.Unmarshal([]byte(hookfixtures.Expand(string(raw), sandbox)), &args); err != nil {
		t.Fatal(err)
	}
	return args
}

func decodeString(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func decodeInput(t *testing.T, raw json.RawMessage) any {
	t.Helper()
	v, ok := parseJSON(raw)
	if !ok {
		t.Fatalf("input %s is not JSON", raw)
	}
	return v
}

// skipWindowsGoldens skips a test that replays goldens recorded on Linux: on Windows the
// sandbox paths differ until RIG-109 covers them.
func skipWindowsGoldens(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("RIG-109: this test compares against the Linux-recorded goldens; on Windows it needs testdata/golden/windows or the *-windows.yaml differences (paths differ)")
	}
}

// denyAll is the test's own rule: it denies every call.
func denyAll(*Guard, any) string { return "this call is denied." }

// TestRecordedCases replays every case of tests/planning-guard.test.ts recorded in
// testdata/hooks/planning-guard.json: each exported call against its Go function, and each hook
// run (every spawn and plain-JSON decide) through Run.
func TestRecordedCases(t *testing.T) {
	skipWindowsGoldens(t)
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, Name)
	if err != nil {
		t.Fatal(err)
	}
	src, err := hookfixtures.LoadSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(suite.Cases) != src.Cases[Name] || len(suite.Cases) != 317 {
		t.Fatalf("%d cases, source.json says %d, the ticket 317", len(suite.Cases), src.Cases[Name])
	}
	hooks := 0
	for _, c := range suite.Cases {
		t.Run(c.Name, func(t *testing.T) {
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			if c.Kind == hookfixtures.KindCall {
				checkCall(t, c, sandbox)
			}
			if c.Hook != nil {
				hooks++
				checkHook(t, c.Hook, sandbox)
			}
		})
	}
	if hooks != 248 {
		t.Errorf("%d hook runs replayed, want 248", hooks)
	}
}

func checkCall(t *testing.T, c hookfixtures.Case, sandbox string) {
	t.Helper()
	t.Chdir(hookfixtures.Expand(c.Cwd, sandbox))
	g := New(hostOf(c.Env, sandbox))
	args := decodeArgs(t, c.Args, sandbox)
	var got string
	switch c.Func {
	case "blockMessage":
		got = BlockMessage(decodeString(t, args[0]))
	case "writerAgentDetail":
		got = WriterAgentDetail(decodeString(t, args[0]))
	case "t3LaunchDetail":
		got = T3LaunchDetail(decodeString(t, args[0]))
	case "repoRoot":
		got = g.RepoRoot(decodeString(t, args[0]))
	case "fileWriteRule":
		got = FileWriteRule(g, decodeInput(t, args[0]))
	case "writerAgentRule":
		got = WriterAgentRule(g, decodeInput(t, args[0]))
	case "decide":
		rules := Rules
		if len(args) > 1 {
			var fns []map[string]string
			if json.Unmarshal(args[1], &fns) != nil || len(fns) != 1 || fns[0]["$function"] != "denyAll" {
				t.Fatalf("unknown rules %s", args[1])
			}
			rules = []Rule{denyAll}
		}
		got, _ = g.Decide(decodeInput(t, args[0]), rules)
	default:
		t.Fatalf("no Go port for call %s", c.Func)
	}
	if c.Throws != "" {
		t.Fatalf("%s: recorded throw %q", c.Src, c.Throws)
	}
	want := ""
	if !c.IsUndefined() {
		s, ok := c.ResultString()
		if !ok {
			t.Fatalf("%s: result %s is not a string", c.Src, c.Result)
		}
		want = hookfixtures.Expand(s, sandbox)
	}
	if got != want {
		t.Errorf("%s: %s\ngot  %q\nwant %q", c.Src, c.Assert, got, want)
	}
}

func checkHook(t *testing.T, h *hookfixtures.HookRun, sandbox string) {
	t.Helper()
	t.Chdir(hookfixtures.Expand(h.Cwd, sandbox))
	var out bytes.Buffer
	code := Run(strings.NewReader(hookfixtures.Expand(h.Stdin, sandbox)), &out, hostOf(h.Env, sandbox))
	if want := hookfixtures.Expand(h.Stdout, sandbox); code != h.ExitCode || out.String() != want || h.Stderr != "" {
		t.Errorf("hook run: code %d stdout %q\nwant code %d stdout %q stderr %q", code, out.String(), h.ExitCode, want, h.Stderr)
	}
}
