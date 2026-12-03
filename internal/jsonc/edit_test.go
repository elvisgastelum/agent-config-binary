package jsonc

import "testing"

func TestModifyApplyEdits(t *testing.T) {
	two := &FormattingOptions{TabSize: 2, InsertSpaces: true, EOL: "\n"}
	tab := &FormattingOptions{TabSize: 1, InsertSpaces: false, EOL: "\n"}
	num := func(s string) *Value { return NewNumber(s) }
	tests := []struct {
		name  string
		text  string
		path  []any
		value *Value
		fmt   *FormattingOptions
		want  string
	}{
		{"insert into {}", "{}", []any{"a"}, num("1"), two, "{\n  \"a\": 1\n}"},
		{"insert into empty doc", "", []any{"a"}, num("1"), two, "{\n  \"a\": 1\n}"},
		{"remove first", `{"a":1,"b":2,"c":3}`, []any{"a"}, nil, two, "{\n  \"b\": 2,\n  \"c\": 3\n}"},
		{"remove middle", `{"a":1,"b":2,"c":3}`, []any{"b"}, nil, two, "{\n  \"a\": 1,\n  \"c\": 3\n}"},
		{"remove last", `{"a":1,"b":2,"c":3}`, []any{"c"}, nil, two, "{\n  \"a\": 1,\n  \"b\": 2\n}"},
		{"nested missing parents", `{"x":1}`, []any{"a", "b", 0, "c"}, NewBool(true), two,
			"{\n  \"x\": 1,\n  \"a\": {\n    \"b\": [\n      {\n        \"c\": true\n      }\n    ]\n  }\n}"},
		{"tab indentation", `{"x":{}}`, []any{"x", "y"},
			NewObject(Member{"k", NewArray(num("1"), num("2"))}), tab,
			"{\n\t\"x\": {\n\t\t\"y\": {\n\t\t\t\"k\": [\n\t\t\t\t1,\n\t\t\t\t2\n\t\t\t]\n\t\t}\n\t}\n}"},
		{"set array index", `[1,2,3]`, []any{1}, NewString("s"), two, `[1,"s",3]`},
		{"append array", `[1,2,3]`, []any{-1}, num("4"), two, "[\n  1,\n  2,\n  3,\n  4\n]"},
		{"remove array index", `[1,2,3]`, []any{1}, nil, two, "[\n  1,\n  3\n]"},
		{"no formatting", `{"a": 1}`, []any{"b"}, num("2"), nil, `{"a": 1,"b": 2}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			edits, err := Modify(tc.text, tc.path, tc.value, ModificationOptions{Formatting: tc.fmt})
			if err != nil {
				t.Fatal(err)
			}
			got, err := ApplyEdits(tc.text, edits)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestModifyErrors(t *testing.T) {
	_, err := Modify("", []any{}, nil, ModificationOptions{})
	if err == nil || err.Error() != "Can not delete in empty document" {
		t.Errorf("got %v", err)
	}
	_, err = Modify(`{"a":1}`, []any{"a", "b"}, NewNull(), ModificationOptions{})
	if err == nil || err.Error() != "Can not add index to parent of type number" {
		t.Errorf("got %v", err)
	}
}

func TestFormat(t *testing.T) {
	two := FormattingOptions{TabSize: 2, InsertSpaces: true, EOL: "\n"}
	in := "{\"a\":1,\n\"b\":[1,2]}"
	got, err := ApplyEdits(in, Format(in, nil, two))
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"a\": 1,\n  \"b\": [\n    1,\n    2\n  ]\n}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	two.InsertFinalNewline = true
	got, _ = ApplyEdits(`{"a":1}`, Format(`{"a":1}`, nil, two))
	if want := "{\n  \"a\": 1\n}\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestApplyEditsOverlap(t *testing.T) {
	_, err := ApplyEdits("abcdef", []Edit{{0, 3, "x"}, {2, 1, "y"}})
	if err == nil || err.Error() != "Overlapping edit" {
		t.Errorf("got %v", err)
	}
}
