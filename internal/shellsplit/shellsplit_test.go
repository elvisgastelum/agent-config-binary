package shellsplit

import (
	"reflect"
	"testing"
)

const (
	homeVariable  = "SHELL_SPLIT_TEST_HOME"
	unsetVariable = "SHELL_SPLIT_TEST_UNSET"
	homeValue     = "/test/home"
	heredocCat    = "cat <<EOF\n a | b\nEOF\necho x"
	heredocTabs   = "cat <<-EOF\n\tx | y\n\tEOF\necho z"
)

// texts is the words of each command of each pipeline, as text only.
func texts(command string) [][][]string { return textsIn(command, nil) }

func textsIn(command string, env map[string]string) [][][]string {
	out := [][][]string{}
	for _, pipeline := range Parse(command, env) {
		p := [][]string{}
		for _, words := range pipeline {
			w := []string{}
			for _, word := range words {
				w = append(w, word.Text)
			}
			p = append(p, w)
		}
		out = append(out, p)
	}
	return out
}

// textCases are the cases of tests/shell-split.test.ts that compare word texts.
var textCases = []struct {
	name    string
	command string
	want    [][][]string
}{
	{"pipe", "a | b", [][][]string{{{"a"}, {"b"}}}},
	{"pipe with errors", "a |& b", [][][]string{{{"a"}, {"b"}}}},
	{"and", "a && b", [][][]string{{{"a"}}, {{"b"}}}},
	{"or", "a || b", [][][]string{{{"a"}}, {{"b"}}}},
	{"semicolon", "a; b", [][][]string{{{"a"}}, {{"b"}}}},
	{"background", "a & b", [][][]string{{{"a"}}, {{"b"}}}},
	{"newline", "a\nb", [][][]string{{{"a"}}, {{"b"}}}},
	{"pipes of one pipeline", "a | b |& c", [][][]string{{{"a"}, {"b"}, {"c"}}}},
	{"subshell", "(a; b)", [][][]string{{{"a"}}, {{"b"}}}},
	{"quotes", `echo "a | b" 'c && d' e`, [][][]string{{{"echo", "a | b", "c && d", "e"}}}},
	{"escapes", "echo e\\ f a\\|b", [][][]string{{{"echo", "e f", "a|b"}}}},
	{"descriptor duplicate", "cmd 2>&1 | tee log", [][][]string{{{"cmd"}, {"tee", "log"}}}},
	{"heredoc", heredocCat, [][][]string{{{"cat"}}, {{"echo", "x"}}}},
	{"heredoc with tabs", heredocTabs, [][][]string{{{"cat"}}, {{"echo", "z"}}}},
}

func TestParseTexts(t *testing.T) {
	for _, tc := range textCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := texts(tc.command); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("texts(%q) = %q, want %q", tc.command, got, tc.want)
			}
		})
	}
}

func TestParseExpandsVariables(t *testing.T) {
	env := map[string]string{homeVariable: homeValue}
	command := "echo $" + homeVariable + " ${" + homeVariable + "} ${" + unsetVariable + ":-fallback}"
	want := [][][]string{{{"echo", homeValue, homeValue, "fallback"}}}
	if got := textsIn(command, env); !reflect.DeepEqual(got, want) {
		t.Errorf("texts(%q) = %q, want %q", command, got, want)
	}
}

func TestParseMarksRedirectTargets(t *testing.T) {
	want := []Pipeline{{{
		{Text: "cmd"},
		{Text: "out", Output: true},
		{Text: "err", Output: true},
		{Text: "both", Output: true},
		{Text: "in", Input: true},
	}}}
	if got := Parse("cmd > out 2> err &> both < in", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
}

func TestParseKeepsEmptyCommands(t *testing.T) {
	want := []Pipeline{{{{Text: "a"}}}, {{}}}
	if got := Parse("a;", nil); !reflect.DeepEqual(got, want) {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
}

// recordedCases pin edge behaviour beyond tests/shell-split.test.ts, with outputs recorded from the
// TypeScript assets/shell-split.mjs (v0.26.0) under Node.
var recordedCases = []struct {
	command string
	want    []Pipeline
	names   []string
}{
	{"echo >&file", []Pipeline{{{{Text: "echo"}, {Text: "file", Output: true}}}}, []string{"echo"}},
	// `<<<` reads as `<` then a `<<` heredoc, so its word becomes a heredoc delimiter.
	{"cat <<< x | y", []Pipeline{{{{Text: "cat"}}, {{Text: "y"}}}}, []string{"cat", "y"}},
	// JavaScript's `\s` breaks on U+00A0 and U+FEFF but not on U+0085.
	{"a\u00a0b\u0085c\ufeffd", []Pipeline{{{{Text: "a"}, {Text: "b\u0085c"}, {Text: "d"}}}}, []string{"a"}},
	// A redirect with no target marks the next word, even past a list operator.
	{"cmd > ; x", []Pipeline{{{{Text: "cmd"}}}, {{{Text: "x", Output: true}}}}, []string{"cmd", "x"}},
	{"cat <<A <<B\nA\nB\necho z", []Pipeline{{{{Text: "cat"}}}, {{{Text: "echo"}, {Text: "z"}}}}, []string{"cat", "echo"}},
	{`echo "x\"y" 'a\b'`, []Pipeline{{{{Text: "echo"}, {Text: `x"y`}, {Text: `a\b`}}}}, []string{"echo"}},
	{"/ //x", []Pipeline{{{{Text: "/"}, {Text: "//x"}}}}, []string{""}},
}

func TestParseRecorded(t *testing.T) {
	for _, tc := range recordedCases {
		got := Parse(tc.command, nil)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Parse(%q) = %+v, want %+v", tc.command, got, tc.want)
			continue
		}
		names := []string{}
		for _, pipeline := range got {
			for _, words := range pipeline {
				names = append(names, CommandName(words))
			}
		}
		if !reflect.DeepEqual(names, tc.names) {
			t.Errorf("CommandName of Parse(%q) = %q, want %q", tc.command, names, tc.names)
		}
	}
}

func TestCommandName(t *testing.T) {
	cases := map[string]string{
		"FOO=1 bar --x":      "bar",
		"env X=1 tee":        "tee",
		"command ls -la":     "ls",
		"sudo -n tee -a log": "tee",
		"/usr/bin/tee log":   "tee",
	}
	for command, want := range cases {
		if got := CommandName(Parse(command, nil)[0][0]); got != want {
			t.Errorf("CommandName(%q) = %q, want %q", command, got, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, tc := range textCases {
		f.Add(tc.command)
	}
	f.Add("echo $" + homeVariable + " ${" + homeVariable + "} ${" + unsetVariable + ":-fallback}")
	f.Add("cmd > out 2> err &> both < in")
	f.Add("FOO=1 bar --x")
	f.Add("sudo -n tee -a log")
	f.Add("/usr/bin/tee log")
	for _, tc := range recordedCases {
		f.Add(tc.command)
	}
	f.Fuzz(func(t *testing.T, command string) {
		env := map[string]string{homeVariable: homeValue}
		for _, pipeline := range Parse(command, env) {
			if len(pipeline) == 0 {
				t.Fatalf("Parse(%q) produced an empty pipeline", command)
			}
			for _, words := range pipeline {
				_ = CommandName(words)
				for _, w := range words {
					if w.Text == "" {
						t.Fatalf("Parse(%q) produced an empty word", command)
					}
				}
			}
		}
	})
}
