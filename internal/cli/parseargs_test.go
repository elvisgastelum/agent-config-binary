package cli

import (
	"slices"
	"strings"
	"testing"
)

func TestCheckParseArgs(t *testing.T) {
	unknown := func(o string) string {
		return "Unknown option '" + o + "'. To specify a positional argument starting with a '-', place it at the end of the command after '--', as in '-- \"" + o + "\""
	}
	ambiguous := "Option '--model' argument is ambiguous.\nDid you forget to specify the option argument for '--model'?\nTo specify an option argument starting with a dash use '--model=-XYZ'."
	cases := []struct {
		args  []string
		pos   []string
		wants string
	}{
		{[]string{"--model", "-x"}, nil, ambiguous},
		{[]string{"--model", "-"}, nil, ""},
		{[]string{"--json=1"}, nil, "Option '--json' does not take an argument"},
		{[]string{"-yx"}, nil, unknown("-x")},
		{[]string{"--tier"}, nil, "Option '--tier <value>' argument missing"},
		{[]string{"-y=1"}, nil, unknown("-=")},
		{[]string{"--model", "--json"}, nil, ambiguous},
		{[]string{"-yv"}, nil, ""},
		{[]string{"--", "--bogus"}, []string{"--bogus"}, ""},
		{[]string{"--=x"}, nil, unknown("--=x")},
		{[]string{"-é"}, nil, unknown("-é")},
		{[]string{"-yé"}, nil, unknown("-é")},
		{[]string{"---x"}, nil, unknown("---x")},
		{[]string{"-"}, []string{"-"}, ""},
		{[]string{"--no-json"}, nil, unknown("--no-json")},
		{[]string{"install", "--bogus"}, nil, unknown("--bogus")},
		{[]string{"delegate", "read", "--yes", "task"}, []string{"delegate", "read", "task"}, ""},
		{[]string{"--model=-x", "install"}, []string{"install"}, ""},
	}
	for _, c := range cases {
		pos, err := checkParseArgs(c.args)
		if c.wants == "" {
			if err != nil {
				t.Errorf("%q: unexpected error %v", c.args, err)
			} else if !slices.Equal(pos, c.pos) {
				t.Errorf("%q: positionals %q, want %q", c.args, pos, c.pos)
			}
			continue
		}
		if err == nil {
			t.Errorf("%q: want error %q", c.args, c.wants)
			continue
		}
		if want := c.wants + "\n" + parseArgsHint; err.Error() != want {
			t.Errorf("%q: error %q, want %q", c.args, err.Error(), want)
		}
		if ExitCode(err) != ExitUsage {
			t.Errorf("%q: exit code %d, want %d", c.args, ExitCode(err), ExitUsage)
		}
		if !strings.HasSuffix(err.Error(), "\n"+parseArgsHint) {
			t.Errorf("%q: missing hint", c.args)
		}
	}
}
