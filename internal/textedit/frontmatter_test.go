package textedit

import "testing"

func strp(s string) *string { return &s }

func TestGetFrontmatter(t *testing.T) {
	tests := []struct {
		name, text, key string
		want            FrontmatterValue
	}{
		{"present", "---\nname: foo\n---\nbody\n", "name", FrontmatterValue{true, "foo", "foo"}},
		{"absent key", "---\nname: foo\n---\n", "model", FrontmatterValue{}},
		{"double quoted", "---\nname: \"x\"\n---\n", "name", FrontmatterValue{true, "x", "\"x\""}},
		{"single quoted", "---\nname: 'x'\n---\n", "name", FrontmatterValue{true, "x", "'x'"}},
		{"mismatched quotes", "---\nname: \"x'\n---\n", "name", FrontmatterValue{true, "\"x'", "\"x'"}},
		{"no frontmatter", "name: foo\n", "name", FrontmatterValue{}},
		{"no closing fence", "---\nname: foo\n", "name", FrontmatterValue{}},
		{"key outside fence", "---\na: 1\n---\nname: foo\n", "name", FrontmatterValue{}},
		{"model line", "---\nmodel: opus\n---\n", "model", FrontmatterValue{true, "opus", "opus"}},
		{"prefix is key colon", "---\nmodels: a\nmodel: b\n---\n", "model", FrontmatterValue{true, "b", "b"}},
		{"empty value", "---\nmodel:\n---\n", "model", FrontmatterValue{true, "", ""}},
		{"trimmed raw", "---\nmodel:   opus  \n---\n", "model", FrontmatterValue{true, "opus", "opus"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetFrontmatter(tc.text, tc.key); got != tc.want {
				t.Fatalf("got %+v want %+v", got, tc.want)
			}
		})
	}
}

func TestSetFrontmatter(t *testing.T) {
	tests := []struct {
		name, text, key string
		value           *string
		want            string
	}{
		{"replace", "---\nmodel: a\nname: n\n---\nbody\n", "model", strp("b"), "---\nmodel: b\nname: n\n---\nbody\n"},
		{"append before fence", "---\nname: n\n---\nbody\n", "model", strp("b"), "---\nname: n\nmodel: b\n---\nbody\n"},
		{"append after multi-line value", "---\ndesc: |\n  a\n  b\n---\nx", "model", strp("b"), "---\ndesc: |\n  a\n  b\nmodel: b\n---\nx"},
		{"delete", "---\nmodel: a\nname: n\n---\nbody\n", "model", nil, "---\nname: n\n---\nbody\n"},
		{"delete absent", "---\nname: n\n---\nbody\n", "model", nil, "---\nname: n\n---\nbody\n"},
		{"empty fence", "---\n---\n", "a", strp("b"), "---\na: b\n---\n"},
		{"newline in value", "---\n---\nbody", "k", strp("x\ny"), "---\nk: x\ny\n---\nbody"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SetFrontmatter(tc.text, tc.key, tc.value)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
	for _, text := range []string{"body\n", "---\nname: n\n"} {
		if _, err := SetFrontmatter(text, "k", strp("v")); err == nil || err.Error() != "file has no frontmatter" {
			t.Fatalf("%q: err %v", text, err)
		}
	}
}

func TestUnquote(t *testing.T) {
	tests := []struct{ in, want string }{
		{"\"a\"", "a"},
		{"'a'", "a"},
		{"\"a'", "\"a'"},
		{"\"", "\""},
		{"  'b'  ", "b"},
		{"plain", "plain"},
		{"''", ""},
	}
	for _, tc := range tests {
		if got := Unquote(tc.in); got != tc.want {
			t.Errorf("Unquote(%q) = %q want %q", tc.in, got, tc.want)
		}
	}
}
