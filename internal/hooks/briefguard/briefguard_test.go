package briefguard

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

// envOf turns a recorded env map into an Env, expanding the sandbox placeholder.
func envOf(m map[string]string, sandbox string) Env {
	return func(name string) string { return hookfixtures.Expand(m[name], sandbox) }
}

// expandJSON decodes raw after replacing the sandbox placeholder in its text.
func expandJSON(t *testing.T, raw json.RawMessage, sandbox string, v any) {
	t.Helper()
	// The sandbox is a temp path, so it needs no JSON escaping.
	dec := json.NewDecoder(strings.NewReader(hookfixtures.Expand(string(raw), sandbox)))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		t.Fatal(err)
	}
}

func skipWindowsGap(t *testing.T, name string) {
	t.Helper()
	if runtime.GOOS == "windows" && hookfixtures.BriefGuardWindowsGaps[name] {
		t.Skip(hookfixtures.BriefGuardWindowsGapReason)
	}
}

// TestRecordedCases replays every case of tests/brief-guard.test.ts recorded in
// testdata/hooks/brief-guard.json: each decide and briefProblems call against the Go function,
// and each hook run (every spawn and plain-JSON decide) through Run.
func TestRecordedCases(t *testing.T) {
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
	if len(suite.Cases) != src.Cases[Name] || len(suite.Cases) == 0 {
		t.Fatalf("%d cases, source.json says %d", len(suite.Cases), src.Cases[Name])
	}
	for _, c := range suite.Cases {
		t.Run(c.Name, func(t *testing.T) {
			skipWindowsGap(t, c.Name)
			sandbox := hookfixtures.Sandbox(t, dir, c.Tree)
			if c.Kind == hookfixtures.KindCall {
				checkCall(t, c, sandbox)
			}
			if c.Hook != nil {
				checkHook(t, c.Hook, sandbox)
			}
		})
	}
}

func checkCall(t *testing.T, c hookfixtures.Case, sandbox string) {
	t.Helper()
	var args []json.RawMessage
	expandJSON(t, c.Args, sandbox, &args)
	var got any
	switch c.Func {
	case "decide":
		var input any
		expandJSON(t, args[0], sandbox, &input)
		// decide reads process.env: the test process's recorded env.
		if reason, ok := Decide(input, envOf(c.Env, sandbox)); ok {
			got = reason
		}
	case "briefProblems":
		var text string
		expandJSON(t, args[0], sandbox, &text)
		got = BriefProblems(text)
	default:
		t.Fatalf("no Go port of %s (%s)", c.Func, c.Src)
	}
	if c.IsUndefined() {
		if got != nil {
			t.Errorf("%s: %s\ngot %#v, want undefined", c.Src, c.Assert, got)
		}
		return
	}
	var want any
	expandJSON(t, c.Result, sandbox, &want)
	gotJSON, _ := json.Marshal(got)
	var gotAny any
	expandJSON(t, gotJSON, "", &gotAny)
	if !reflect.DeepEqual(gotAny, want) {
		t.Errorf("%s: %s\ngot  %s\nwant %s", c.Src, c.Assert, gotJSON, hookfixtures.Expand(string(c.Result), sandbox))
	}
}

func checkHook(t *testing.T, h *hookfixtures.HookRun, sandbox string) {
	t.Helper()
	var out bytes.Buffer
	code := Run(strings.NewReader(hookfixtures.Expand(h.Stdin, sandbox)), &out, envOf(h.Env, sandbox))
	if want := hookfixtures.Expand(h.Stdout, sandbox); out.String() != want || code != h.ExitCode {
		t.Errorf("hook run: code %d, stdout\n%s\nwant code %d, stdout\n%s", code, out.String(), h.ExitCode, want)
	}
}

// recordedMatcher is BRIEF_GUARD_MATCHER of src/brief.ts in agent-config v0.26.0, as the TS CLI
// wrote it into settings.json in the recorded goldens (matcher_test.go pins brief.GuardMatcher
// to it).
const recordedMatcher = `^(?:Agent|Task|Bash|Write|mcp__t3-code__delegate_task|mcp__t3-code__t3_thread_launch|mcp__t3-code__create_threads)$`

// RecordedMatcher exports recordedMatcher to the external test package.
const RecordedMatcher = recordedMatcher

// TestMatcherNamesCheckedTools checks the recorded matcher names exactly the tools the guard
// checks.
func TestMatcherNamesCheckedTools(t *testing.T) {
	re := regexp.MustCompile(recordedMatcher)
	checked := []string{"Agent", "Task", shellTool, writeTool, t3DelegateTool, t3ThreadLaunchTool, t3CreateThreadsTool}
	for _, tool := range checked {
		if !re.MatchString(tool) {
			t.Errorf("matcher misses %s, which the guard checks", tool)
		}
	}
	if n := strings.Count(recordedMatcher, "|") + 1; n != len(checked) {
		t.Errorf("matcher names %d tools, the guard checks %d", n, len(checked))
	}
}

func TestEdgeInputsPass(t *testing.T) {
	env := func(string) string { return "" }
	for _, in := range []string{"null", `"x"`, "1", "[]", `{"tool_name":"Agent","tool_input":"x"}`, "not json", "",
		`{"tool_name":"Agent","tool_input":{"prompt":"Phase: plan"}} x`} {
		var out bytes.Buffer
		if code := Run(strings.NewReader(in), &out, env); code != 0 || out.Len() != 0 {
			t.Errorf("%s: code %d, stdout %q", in, code, out.String())
		}
	}
}

// TestJSSemantics pins the JavaScript behaviour the port reproduces where Go differs.
func TestJSSemantics(t *testing.T) {
	for in, want := range map[string]string{
		"Phase: plan": "plan", "PHASE:REVIEW x": "review", "phase:\u00a0\u3000risk": "risk",
		"Pha\u017fe: plan": "", "Phase: \u212alan": "", "Phase:": "", "Phases: plan": "",
	} {
		if got := phaseOf(in); got != want {
			t.Errorf("phaseOf(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]bool{
		"/continue": true, "/continue parallel 2": true, "/continue\u2003x": true,
		"/continuex": false, "/continue\u0085": false, " /continue": false,
	} {
		if got := startsWithContinue(in); got != want {
			t.Errorf("startsWithContinue(%q) = %v, want %v", in, got, want)
		}
	}
	if got := jsTrim("\ufeff\u0085x\u2028 "); got != "\u0085x" {
		t.Errorf("jsTrim = %q", got)
	}
	for v, want := range map[any]string{
		nil: "null", true: "true", json.Number("1e21"): "1e+21", json.Number("1e-7"): "1e-7",
		json.Number("0.5"): "0.5", json.Number("-0"): "0", json.Number("1e999"): "Infinity",
	} {
		if got := jsString(v); got != want {
			t.Errorf("jsString(%#v) = %q, want %q", v, got, want)
		}
	}
	if got := jsString([]any{"ladder-read-deep", nil, map[string]any{}}); got != "ladder-read-deep,,[object Object]" {
		t.Errorf("jsString(array) = %q", got)
	}
	if rungOf([]any{"ladder-read-deep"}, nil) != "deep" || rungOf(nil, "Claude-OPUS-5") != "deep" || rungOf("x", "fable") != "" {
		t.Error("rungOf does not coerce like the TS guard")
	}
	for v, want := range map[any]bool{nil: false, "": false, "x": true, json.Number("0"): false, json.Number("2"): true, false: false} {
		if jsTruthy(v) != want {
			t.Errorf("jsTruthy(%#v) != %v", v, want)
		}
	}
}

// TestHandoffCoercion checks the deny text for odd subagent_type and model values.
func TestHandoffCoercion(t *testing.T) {
	env := func(string) string { return "" }
	for in, want := range map[string]string{
		`{"tool_name":"Agent","tool_input":{"prompt":"Phase: plan","subagent_type":7,"model":"fable"}}`:          "not `7` with model \"fable\".",
		`{"tool_name":"Agent","tool_input":{"prompt":"Phase: plan","subagent_type":null,"model":0}}`:             "not `the default agent`.",
		`{"tool_name":"mcp__t3-code__delegate_task","tool_input":{"task":"Phase: risk","target":{"model":"x"}}}`: "not `the default agent` with model \"x\".\nIn delegate_task, set `target.model` to a deep model.",
	} {
		var input any
		dec := json.NewDecoder(strings.NewReader(in))
		dec.UseNumber()
		if err := dec.Decode(&input); err != nil {
			t.Fatal(err)
		}
		got, ok := Decide(input, env)
		if !ok || !strings.Contains(got, want) {
			t.Errorf("%s: got %q, want it to contain %q", in, got, want)
		}
	}
}

// TestCopyReadsOnlyTheBrief checks the copy check's file outcomes beyond the recorded cases.
func TestCopyReadsOnlyTheBrief(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the brief guard does not resolve ~/ and $HOME/ brief paths in bash commands on Windows (decide returns no deny for a missing brief); same brief-guard Windows path gap as the recorded cases (RIG-111)")
	}
	home := t.TempDir()
	briefs := filepath.Join(home, ".local", "state", "agent-config", "briefs")
	if err := os.MkdirAll(filepath.Join(briefs, "dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := func(name string) string {
		if name == "HOME" {
			return home
		}
		return ""
	}
	decide := func(command string, cwd any) (string, bool) {
		return Decide(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}, "cwd": cwd}, env)
	}
	if r, ok := decide("pbcopy < ~/.local/state/agent-config/briefs/X.md", nil); !ok || !strings.Contains(r, filepath.Join(briefs, "X.md")+" does not exist yet") {
		t.Errorf("missing brief under ~: %q %v", r, ok)
	}
	if _, ok := decide("pbcopy < ~/.local/state/agent-config/briefs/dir.md", nil); ok {
		t.Error("a brief path that is a directory must pass (the read fails with EISDIR)")
	}
	if _, ok := decide("pbcopy < agent-config/briefs/X.md", nil); ok {
		t.Error("a relative brief with no cwd must pass")
	}
	if r, ok := decide("pbcopy < $HOME/.local/state/agent-config/briefs/X.md", "/"); !ok || !strings.Contains(r, "does not exist yet") {
		t.Errorf("$HOME brief: %q %v", r, ok)
	}
}

// TestTildeWithoutHomePasses pins the one deviation from the TS guard: with HOME empty, Node's
// os.homedir() reads the user database, while agi lets a `~/` brief copy through unchecked.
func TestTildeWithoutHomePasses(t *testing.T) {
	input := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{
		"command": "pbcopy < ~/.local/state/agent-config/briefs/X.md"}, "cwd": "/"}
	if r, ok := Decide(input, func(string) string { return "" }); ok {
		t.Errorf("denied with HOME empty: %q", r)
	}
}

func TestJSReplacement(t *testing.T) {
	// "~/x".replace(/^~(?=\/)/, repl) in node.
	for repl, want := range map[string]string{
		"/h": "/h", "/h$&x": "/h~x", "/h$$": "/h$", "/h$`x": "/hx", "/h$'": "/h/x", "/h$1$<$": "/h$1$<$",
	} {
		if got := jsReplacement(repl, "/x"); got != want {
			t.Errorf("jsReplacement(%q) = %q, want %q", repl, got, want)
		}
	}
}

func TestParseEnvObjectPrototype(t *testing.T) {
	env := func(name string) string {
		if name == "toString" {
			return "set"
		}
		return ""
	}
	got := parseEnv("$constructor ${toString} $__proto__ $UNSET", env)
	want := map[string]string{"constructor": "function Object() { [native code] }", "toString": "set", "__proto__": "[object Object]"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseEnv = %v, want %v", got, want)
	}
}
