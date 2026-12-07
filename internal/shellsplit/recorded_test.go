package shellsplit

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hookfixtures"
)

// TestRecordedCases replays every call the TypeScript shell-split test made against Parse and
// CommandName and compares the full results, redirect flags included.
func TestRecordedCases(t *testing.T) {
	dir, err := hookfixtures.Dir()
	if err != nil {
		t.Fatal(err)
	}
	source, err := hookfixtures.LoadSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	suite, err := hookfixtures.Load(dir, "shell-split")
	if err != nil {
		t.Fatal(err)
	}
	if want := source.Cases["shell-split"]; want == 0 || len(suite.Cases) != want {
		t.Fatalf("recorded %d shell-split cases, source.json says %d", len(suite.Cases), want)
	}
	for _, c := range suite.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Kind != hookfixtures.KindCall || c.Throws != "" {
				t.Fatalf("kind %q throws %q: only plain calls are replayed", c.Kind, c.Throws)
			}
			env := map[string]string{}
			for k, v := range c.Env {
				env[k] = hookfixtures.Expand(v, "/sandbox")
			}
			switch c.Func {
			case "parse":
				var args []string
				var want []Pipeline
				decode(t, c.Args, &args)
				decode(t, c.Result, &want)
				if len(args) != 1 {
					t.Fatalf("parse args %s: want one command", c.Args)
				}
				if got := Parse(args[0], env); !reflect.DeepEqual(got, want) {
					t.Errorf("Parse(%q) = %+v, want %+v (%s)", args[0], got, want, c.Src)
				}
			case "commandName":
				var args []Command
				var want string
				decode(t, c.Args, &args)
				decode(t, c.Result, &want)
				if len(args) != 1 {
					t.Fatalf("commandName args %s: want one command", c.Args)
				}
				if got := CommandName(args[0]); got != want {
					t.Errorf("CommandName(%+v) = %q, want %q (%s)", args[0], got, want, c.Src)
				}
			default:
				t.Fatalf("unknown recorded function %q", c.Func)
			}
		})
	}
}

func decode(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
}
