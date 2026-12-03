package jsonc

import "testing"

func TestFormatFor(t *testing.T) {
	cases := []struct {
		name, text string
		spaces     bool
		size       int
	}{
		{"two", "{\n  \"a\": 1\n}", true, 2},
		{"four", "{\n    \"a\": 1\n}", true, 4},
		{"tabs", "{\n\t\"a\": 1\n}", false, 1},
		{"crlf", "{\r\n    \"a\": 1\r\n}", true, 4},
		{"none", "{\"a\":1}", true, 2},
		{"blank-indented-line", "{\n   \n    \"a\": 1\n}", true, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := FormatFor(c.text)
			if f.InsertSpaces != c.spaces || f.TabSize != c.size || f.EOL != "\n" {
				t.Fatalf("got %+v", f)
			}
		})
	}
}

func TestCanonicalJSON(t *testing.T) {
	cases := []struct{ in, want string }{
		{"1e21", "1e+21"},
		{"1e-7", "1e-7"},
		{"0.000001", "0.000001"},
		{"123456789012345680000", "123456789012345680000"},
		{"5e-324", "5e-324"},
		{"9007199254740993", "9007199254740992"},
		{"1e400", "null"},
		{"-1e400", "null"},
		{"-0", "0"},
		{"1.5e300", "1.5e+300"},
		{"-12.50", "-12.5"},
		{"[1, 2.0]", "[1,2]"},
		{`{"b":1,"2":2,"a":3,"1":4}`, `{"1":4,"2":2,"b":1,"a":3}`},
		{`{"__proto__":1,"a":2}`, `{"a":2}`},
		{`{"4294967295":1,"4294967294":2}`, `{"4294967294":2,"4294967295":1}`},
	}
	for _, c := range cases {
		v, err := ParseJSON("x", c.in)
		if err != nil {
			t.Fatal(c.in, err)
		}
		if got := CanonicalJSON(v); got != c.want {
			t.Errorf("%s: got %s want %s", c.in, got, c.want)
		}
	}
}

func TestSetJSONUndefinedIndentCache(t *testing.T) {
	text := "1"
	for i := 0; i < 100; i++ {
		text = `{"a":` + text + "}"
	}
	path := make([]any, 0, 100)
	for i := 0; i < 99; i++ {
		path = append(path, "a")
	}
	path = append(path, "b")
	_, err := SetJSON(text, path, NewNumber("2"))
	want := "Cannot read properties of undefined (reading 'length')"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v want %q", err, want)
	}
}

func TestSetJSONArrayInsertNil(t *testing.T) {
	got, err := SetJSON("[1]", []any{-1}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "[\n  1,undefined\n]"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestArrayEditsClampOnUnclosedComment(t *testing.T) {
	got, err := AppendToArray("[1,{/*", []any{}, NewNumber("2"))
	if err != nil || got != "[1,{/*, 2" {
		t.Fatalf("append: %q %v", got, err)
	}
	if got := RemoveFromArray("[1,{/*", []any{}, 1); got != "[1" {
		t.Fatalf("remove: %q", got)
	}
}

func TestPruneParentsJSSemantics(t *testing.T) {
	// Expected values come from agent-config's pruneParents run under node v26.14.0.
	cases := []struct {
		name, in string
		path     []string
		want     string
		wantErr  string
	}{
		{"proto-chain-empty", `{}`, []string{"__proto__", "__proto__", "x"}, `{}`, ""},
		{"proto-primitive-member", `{"__proto__":1}`, []string{"__proto__", "x"}, `{}`, ""},
		{"array-proto", `{"a":[]}`, []string{"a", "__proto__", "x"}, "", "Can not add index to parent of type array"},
		{"object-proto", `{"a":{}}`, []string{"a", "__proto__", "x"}, `{}`, ""},
		{"inherited-from-proto-member", `{"__proto__":{"b":{}}}`, []string{"b", "x"}, `{"__proto__":{"b":{}}}`, ""},
		{"constructor", `{"a":{}}`, []string{"a", "constructor", "x"}, `{"a":{}}`, ""},
		{"toString", `{"a":{}}`, []string{"a", "toString", "x"}, `{"a":{}}`, ""},
		{"array-length", `{"a":[]}`, []string{"a", "length", "x"}, `{"a":[]}`, ""},
		{"array-constructor", `{"a":[]}`, []string{"a", "constructor", "x"}, `{"a":[]}`, ""},
		{"array-length-nonempty", `{"a":[1]}`, []string{"a", "length", "x"}, `{"a":[1]}`, ""},
		{"proto-null", `{"__proto__":null}`, []string{"__proto__", "x"}, `{"__proto__":null}`, ""},
		{"nested-proto-null", `{"a":{"__proto__":null}}`, []string{"a", "__proto__", "x"}, `{"a":{"__proto__":null}}`, ""},
		{"null-proto-no-inherit", `{"a":{"__proto__":null}}`, []string{"a", "toString", "x"}, `{"a":{"__proto__":null}}`, ""},
		{"proto-array-member", `{"a":{"__proto__":[]}}`, []string{"a", "x"}, `{}`, ""},
		{"proto-object-member", `{"a":{"__proto__":{}}}`, []string{"a", "__proto__", "x"}, "{\n}", ""},
		{"double-proto-deep", `{"a":{"b":{}}}`, []string{"a", "b", "__proto__", "__proto__", "x"}, `{"a":{"b":{}}}`, ""},
		{"array-proto-proto-key", `{"a":[]}`, []string{"a", "__proto__", "__proto__", "k"}, "", "Can not delete in empty document"},
		{"array-proto-proto-key-index", `[[]]`, []string{"0", "__proto__", "__proto__", "k"}, "", "Can not delete in empty document"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := PruneParents(c.in, c.path, 0)
			if c.wantErr != "" {
				if err == nil || err.Error() != c.wantErr {
					t.Fatalf("got %q %v want error %q", got, err, c.wantErr)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("got %q %v want %q", got, err, c.want)
			}
		})
	}
}

func TestGetAtPlainJSON(t *testing.T) {
	root, err := ParseJSON("x", `{"__proto__":{"k":1},"a":[7]}`)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := GetAt(root, []string{"__proto__", "k"}); !ok || v.Num != "1" {
		t.Fatalf("own __proto__ member: %v %v", v, ok)
	}
	if _, ok := GetAt(root, []string{"a", "length"}); ok {
		t.Fatal("length must be absent")
	}
	if _, ok := GetAt(root, []string{"a", "01"}); ok {
		t.Fatal("non-canonical index must be absent")
	}
	empty, _ := ParseJSON("x", `{}`)
	if _, ok := GetAt(empty, []string{"__proto__"}); ok {
		t.Fatal("no prototype emulation")
	}
}

func TestAppendToArrayNil(t *testing.T) {
	got, err := AppendToArray("[1]", []any{}, nil)
	if err != nil || got != "[1, undefined]" {
		t.Fatalf("got %q %v", got, err)
	}
}
