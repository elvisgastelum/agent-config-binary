package commitguard

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

// TestRecordedCases replays every case of tests/commit-guard.test.ts recorded in
// testdata/hooks/commit-guard.json: each decide call against Decide, and each hook run (every
// spawn and plain-JSON decide) through Run.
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
				checkCall(t, c)
			}
			if c.Hook != nil {
				checkHook(t, c.Hook, sandbox)
			}
		})
	}
}

func checkCall(t *testing.T, c hookfixtures.Case) {
	t.Helper()
	if c.Func != "decide" {
		t.Fatalf("no Go port of %s (%s)", c.Func, c.Src)
	}
	var args []any
	if err := json.Unmarshal(c.Args, &args); err != nil {
		t.Fatal(err)
	}
	reason, deny := Decide(args[0])
	if c.IsUndefined() {
		if deny {
			t.Errorf("%s: %s\ngot %q, want undefined", c.Src, c.Assert, reason)
		}
		return
	}
	var want string
	if err := json.Unmarshal(c.Result, &want); err != nil {
		t.Fatal(err)
	}
	if !deny || reason != want {
		t.Errorf("%s: %s\ngot  %q (deny %v)\nwant %q", c.Src, c.Assert, reason, deny, want)
	}
}

func checkHook(t *testing.T, h *hookfixtures.HookRun, sandbox string) {
	t.Helper()
	var out bytes.Buffer
	code := Run(strings.NewReader(hookfixtures.Expand(h.Stdin, sandbox)), &out)
	if want := hookfixtures.Expand(h.Stdout, sandbox); out.String() != want || code != h.ExitCode {
		t.Errorf("hook run: code %d, stdout\n%s\nwant code %d, stdout\n%s", code, out.String(), h.ExitCode, want)
	}
}

// TestDecideEdges pins JavaScript regexp behaviour the recorded cases do not reach. Each want
// is what decide() in commit-guard.mjs returns for the command ("" for undefined).
func TestDecideEdges(t *testing.T) {
	for command, want := range map[string]string{
		"git commit":                             "",
		"git  --no-pager -c x commit -m a":       "",
		"git -c a=b commit -m a":                 "",
		"git --git-dir=.git commit -m a -ma":     "",
		"mygit commit -m a -m b":                 "",
		"my-git commit -m a -m b":                "",
		"/usr/bin/git commit -m a -m b":          "multiple -m",
		"git commit -m a -m b":                   "multiple -m",
		"git commit -m a -m b":                   "multiple -m",
		"git commit -m=a --message b":            "multiple -m",
		"git commit -m a -mx b":                  "",
		"git commit -m a x-m b":                  "",
		"git commit -m a --messages b":           "",
		"git commit -m a -m":                     "multiple -m",
		"git commit -am a\t-vm b":                "multiple -m",
		"git commit -m a\u000b-m b":              "multiple -m",
		"git commit -m 'CO-AUTHORED-BY: x'":      "attribution",
		"git commit -m 'generated with claude'":  "attribution",
		"git commit -m x <<EOF":                  "heredocs",
		"git commit -m x --file":                 "-F/--file",
		"git commit -m x -Fm":                    "multiple -m",
		"git commit -m x\r":                      "",
		"git commit -m x\n":                      "multi-line",
		"git commitx -m a -m b":                  "",
		"git commit\n-m a":                       "multi-line",
		"echo git commit -m a -m b":              "multiple -m",
		"git commit -m a -m-b":                   "",
		"git commit -m a ---message b":           "",
		"git commit -m a -M b":                   "",
		"git commit -m a \u0085-m b":             "",
		"git commit -F x":                        "-F/--file",
		"GIT commit -F x":                        "",
		"git commit -m 'Generated With [CLAUDE'": "attribution",
		"git commit -m 'generated  with claude'": "",
	} {
		reason, deny := Decide(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}})
		switch {
		case want == "" && deny:
			t.Errorf("%q: got deny %q, want pass", command, reason)
		case want != "" && (!deny || !strings.Contains(reason, want)):
			t.Errorf("%q: got %q (deny %v), want a deny containing %q", command, reason, deny, want)
		}
	}
}

// TestLongCommandIsLinear guards against a quadratic flag scan: a 200 KB command of lone
// dashes must decide at once (JS takes milliseconds).
func TestLongCommandIsLinear(t *testing.T) {
	command := "git commit " + strings.Repeat("- ", 100000)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if reason, deny := Decide(map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": command}}); deny {
			t.Errorf("got deny %q, want pass", reason)
		}
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Decide took over 5s on a 200 KB command")
	}
}

func TestEdgeInputsPass(t *testing.T) {
	for _, in := range []string{
		"null", `"x"`, "1", "[]", `{"tool_name":"Bash","tool_input":"git commit -F m"}`,
		`{"tool_name":"Bash","tool_input":{"command":1}}`, `{"tool_name":"Read","tool_input":{"command":"git commit -F m"}}`,
		`{"tool_name":"Bash","tool_input":{"command":"git commit -F m"}} x`, "not json", "",
	} {
		var out bytes.Buffer
		if code := Run(strings.NewReader(in), &out); code != 0 || out.Len() != 0 {
			t.Errorf("%s: code %d, stdout %q", in, code, out.String())
		}
	}
	var out bytes.Buffer
	in := `{"tool_name":"Bash","tool_input":{"command":"git commit -F m"},"x":1e999}`
	if Run(strings.NewReader(in), &out); !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Errorf("large number: stdout %q, want a deny", out.String())
	}
}

func TestQuoteMatchesJSONStringify(t *testing.T) {
	// JSON.stringify output for each input.
	for in, want := range map[string]string{
		`a "b" \c`:           `"a \"b\" \\c"`,
		"<&>  ":              "\"<&>  \"",
		"\b\f\n\r\t\x01\x1f": `"\b\f\n\r\t\u0001\u001f"`,
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}
