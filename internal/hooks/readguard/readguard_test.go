package readguard

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"reflect"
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
	if err := json.Unmarshal([]byte(hookfixtures.Expand(string(raw), sandbox)), v); err != nil {
		t.Fatal(err)
	}
}

// TestRecordedCases replays every case of tests/read-guard.test.ts recorded in
// testdata/hooks/read-guard.json: each decide, bashTargets and words call against the Go
// function, and each hook run (every spawn and plain-JSON decide) through Run.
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
	// A missing env argument defaults to process.env: the test process's recorded env.
	env := envOf(c.Env, sandbox)
	envArg := func(i int) Env {
		if i < len(args) {
			var m map[string]string
			if err := json.Unmarshal(args[i], &m); err != nil {
				t.Fatal(err)
			}
			return func(name string) string { return m[name] }
		}
		return env
	}
	getwd := func() (string, error) { return hookfixtures.Expand(c.Cwd, sandbox), nil }
	var got any
	switch c.Func {
	case "decide":
		var input any
		if err := json.Unmarshal(args[0], &input); err != nil {
			t.Fatal(err)
		}
		if reason, ok := Decide(input, envArg(1), getwd); ok {
			got = reason
		}
	case "bashTargets":
		var command string
		var minLines float64
		_ = json.Unmarshal(args[0], &command)
		_ = json.Unmarshal(args[1], &minLines)
		got = BashTargets(command, minLines, envArg(2))
	case "words":
		var command string
		_ = json.Unmarshal(args[0], &command)
		if w, ok := Words(command, envArg(1)); ok {
			got = w
		}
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
	_ = json.Unmarshal(gotJSON, &gotAny)
	if !reflect.DeepEqual(gotAny, want) {
		t.Errorf("%s: %s\ngot  %s\nwant %s", c.Src, c.Assert, gotJSON, hookfixtures.Expand(string(c.Result), sandbox))
	}
}

func checkHook(t *testing.T, h *hookfixtures.HookRun, sandbox string) {
	t.Helper()
	var out bytes.Buffer
	getwd := func() (string, error) { return hookfixtures.Expand(h.Cwd, sandbox), nil }
	code := Run(strings.NewReader(hookfixtures.Expand(h.Stdin, sandbox)), &out, envOf(h.Env, sandbox), getwd)
	if want := hookfixtures.Expand(h.Stdout, sandbox); out.String() != want || code != h.ExitCode {
		t.Errorf("hook run: code %d, stdout\n%s\nwant code %d, stdout\n%s", code, out.String(), h.ExitCode, want)
	}
}

func TestParseIntAndFormat(t *testing.T) {
	for in, want := range map[string]float64{"500": 500, " 12abc": 12, "-5": -5, "+7": 7, "0x10": 0} {
		if got := parseInt(in); got != want {
			t.Errorf("parseInt(%q) = %v, want %v", in, got, want)
		}
	}
	for _, in := range []string{"", "abc", "-", " "} {
		if got := parseInt(in); !math.IsNaN(got) {
			t.Errorf("parseInt(%q) = %v, want NaN", in, got)
		}
	}
	if got := formatNumber(1e21); got != "1e+21" {
		t.Errorf("formatNumber(1e21) = %q", got)
	}
}

func TestExtname(t *testing.T) {
	// Expectations from node's path.extname.
	for in, want := range map[string]string{
		".png": "", "a/.png": "", "..png": ".png", "a..png": ".png", "a.": ".",
		"x/y.PNG/": ".PNG", "a.b/c": "", ".a.b": ".b", "..": "", "": "", "...": ".",
	} {
		if got := extname(in); got != want {
			t.Errorf("extname(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestQuoteMatchesJSONStringify(t *testing.T) {
	// JSON.stringify output for each input.
	for in, want := range map[string]string{
		`a "b" \c`:           `"a \"b\" \\c"`,
		"<&>  ":              "\"<&>  \"",
		"\b\f\n\r\t\x01\x1f": `"\b\f\n\r\t\u0001\u001f"`,
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestEdgeInputsPass(t *testing.T) {
	getwd := func() (string, error) { return "/", nil }
	env := func(string) string { return "" }
	for _, in := range []string{"null", `"x"`, "1", "[]", `{"tool_name":"Read","tool_input":"x"}`, "not json", ""} {
		var out bytes.Buffer
		if code := Run(strings.NewReader(in), &out, env, getwd); code != 0 || out.Len() != 0 {
			t.Errorf("%s: code %d, stdout %q", in, code, out.String())
		}
	}
}

func TestJSONParseParity(t *testing.T) {
	dir := t.TempDir()
	big := dir + "/big.ts"
	if err := os.WriteFile(big, []byte(strings.Repeat("x\n", 400)), 0o644); err != nil {
		t.Fatal(err)
	}
	getwd := func() (string, error) { return dir, nil }
	env := func(string) string { return "" }
	// json.Marshal escapes the backslashes of a Windows temp path; on Linux it only adds quotes.
	bigJSON, err := json.Marshal(big)
	if err != nil {
		t.Fatal(err)
	}
	read := `"tool_name":"Read","tool_input":{"file_path":` + string(bigJSON) + `}`
	for in, deny := range map[string]bool{
		"{" + read + `,"x":1e999}`:         true,  // JSON.parse makes it Infinity and decides
		"{" + read + `,"agent_id":1e999}`:  false, // Infinity is truthy: a subagent
		"{" + read + `,"agent_id":1e-999}`: true,  // underflows to 0: falsy
		"{" + read + `,"agent_id":0}`:      true,
		" {" + read + "} \n":               true,
		"{" + read + "} x":                 false, // JSON.parse throws on trailing text
		"{" + read + "}{}":                 false,
	} {
		var out bytes.Buffer
		code := Run(strings.NewReader(in), &out, env, getwd)
		if code != 0 || (out.Len() > 0) != deny {
			t.Errorf("%s: code %d, stdout %q, want deny %v", in, code, out.String(), deny)
		}
	}
}
