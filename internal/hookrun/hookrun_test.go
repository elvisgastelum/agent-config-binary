package hookrun

import (
	"bytes"
	"strings"
	"testing"
)

func request(stdin string) (Request, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return Request{
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &errb,
		Env:    func(string) string { return "" },
		Getwd:  func() (string, error) { return "/", nil },
	}, &out, &errb
}

func TestImplemented(t *testing.T) {
	// Each guard's ticket flips its own name by adding internal/hookrun/<guard>.go.
	want := map[string]bool{"read-guard": true, "commit-guard": false, "brief-guard": false, "planning-guard": false, "nope": false}
	for name, ok := range want {
		if Implemented(name) != ok {
			t.Errorf("Implemented(%q) = %v, want %v", name, !ok, ok)
		}
	}
	for name := range handlers {
		if !strings.HasSuffix(name, "-guard") {
			t.Errorf("handler %q is not a known guard name", name)
		}
	}
}

func TestRunDispatches(t *testing.T) {
	req, out, errb := request(`{"tool_name":"Read","tool_input":{"file_path":"/nonexistent"}}`)
	if code := Run("read-guard", req); code != 0 || out.Len() != 0 || errb.Len() != 0 {
		t.Errorf("read-guard: code %d stdout %q stderr %q", code, out, errb)
	}
}

func TestRunFailsClosed(t *testing.T) {
	for name, want := range map[string]string{
		"commit-guard": "error: agi hook commit-guard is not implemented in this build\n",
		"x":            "error: unknown hook \"x\" (known: brief-guard, commit-guard, planning-guard, read-guard)\n",
	} {
		req, out, errb := request("{}")
		if code := Run(name, req); code != ExitBlock || out.Len() != 0 || errb.String() != want {
			t.Errorf("%s: code %d stdout %q stderr %q", name, code, out, errb)
		}
	}
}

func TestRegisterPanics(t *testing.T) {
	for _, name := range []string{"read-guard", "not-a-hook"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Register(%q) did not panic", name)
				}
			}()
			Register(name, func(Request) int { return 0 })
		}()
	}
}
