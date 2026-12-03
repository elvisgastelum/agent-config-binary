package jsonc

import (
	"reflect"
	"testing"
)

func TestParseMarshalRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		in   string
		opts *ParseOptions
		want string
	}{
		{"line comment", "// c\n{\"a\": 1 // x\n}", nil, `{"a":1}`},
		{"block comment", "{/* c */\"a\": /* d */ [1, 2]}", nil, `{"a":[1,2]}`},
		{"trailing comma allowed", `{"a": [1, 2,], "b": 3,}`, &ParseOptions{AllowTrailingComma: true}, `{"a":[1,2],"b":3}`},
		{"exponent literal", `[1e3]`, nil, `[1e3]`},
		{"trailing zero literal", `[10.50]`, nil, `[10.50]`},
		{"big integer literal", `[9007199254740993]`, nil, `[9007199254740993]`},
		{"negative zero literal", `[-0]`, nil, `[-0]`},
		{"html comment string", `{"m": "<!-- BEGIN -->"}`, nil, `{"m":"<!-- BEGIN -->"}`},
		{"escapes", `"a\"b\\c\/d\b\f\n\r\t\u0001é"`, nil, "\"a\\\"b\\\\c/d\\b\\f\\n\\r\\t\\u0001é\""},
		{"surrogate pair", `"😀"`, nil, "\"\U0001F600\""},
		{"line separator raw", "\"  \"", nil, "\"  \""},
		{"duplicate keys", `{"a": 1, "b": 2, "a": 3}`, nil, `{"a":3,"b":2}`},
		{"crlf", "{\r\n  \"a\": 1,\r\n  \"b\": [true, false, null]\r\n}", nil, `{"a":1,"b":[true,false,null]}`},
		{"tabs", "{\n\t\"a\": {\n\t\t\"b\": \"c\"\n\t}\n}", nil, `{"a":{"b":"c"}}`},
		{"empty containers", `{"a": {}, "b": []}`, nil, `{"a":{},"b":[]}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, errs := Parse(tc.in, tc.opts)
			if len(errs) != 0 {
				t.Fatalf("unexpected errors: %v", errs)
			}
			if got := Marshal(v); got != tc.want {
				t.Fatalf("Marshal = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name string
		in   string
		opts *ParseOptions
		want []ParseErrorCode
	}{
		{"trailing comma default", `[1,]`, nil, []ParseErrorCode{ValueExpected}},
		{"trailing comma allowed", `[1,]`, &ParseOptions{AllowTrailingComma: true}, nil},
		{"comments disallowed", `// x
1`, &ParseOptions{DisallowComments: true}, []ParseErrorCode{InvalidCommentToken}},
		{"empty", ``, nil, []ParseErrorCode{ValueExpected}},
		{"empty allowed", ``, &ParseOptions{AllowEmptyContent: true}, nil},
		{"unterminated object", `{"a": 1`, nil, []ParseErrorCode{CloseBraceExpected}},
		{"missing colon", `{"a" 1}`, nil, []ParseErrorCode{ColonExpected}},
		{"extra content", `1 2`, nil, []ParseErrorCode{EndOfFileExpected}},
		{"bad symbol", `foo`, nil, []ParseErrorCode{InvalidSymbol, ValueExpected}},
		{"bad escape", `"\x"`, nil, []ParseErrorCode{InvalidEscapeCharacter}},
		{"bad unicode", `"\u12"`, nil, []ParseErrorCode{InvalidUnicode}},
		{"unterminated string", `"abc`, nil, []ParseErrorCode{UnexpectedEndOfString}},
		{"unterminated comment", `1 /* x`, nil, []ParseErrorCode{UnexpectedEndOfComment}},
		{"end of number", `1.`, nil, []ParseErrorCode{UnexpectedEndOfNumber}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, errs := Parse(tc.in, tc.opts)
			var got []ParseErrorCode
			for _, e := range errs {
				got = append(got, e.Error)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("errors = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseEmptyReturnsNil(t *testing.T) {
	if v, _ := Parse("", nil); v != nil {
		t.Fatalf("Parse(\"\") = %v, want nil", v)
	}
	if n, _ := ParseTree("  \n", nil); n != nil {
		t.Fatalf("ParseTree of blank = %v, want nil", n)
	}
}

func TestParseTreeOffsets(t *testing.T) {
	root, errs := ParseTree(`{"a": 1}`, nil)
	if len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
	if root.Type != NodeObject || root.Offset != 0 || root.Length != 8 || root.Parent != nil {
		t.Fatalf("root = %+v", root)
	}
	prop := root.Children[0]
	if prop.Type != NodeProperty || prop.Offset != 1 || prop.Length != 6 || prop.ColonOffset != 4 || prop.Parent != root {
		t.Fatalf("prop = %+v", prop)
	}
	key, val := prop.Children[0], prop.Children[1]
	if key.Type != NodeString || key.Offset != 1 || key.Length != 3 || key.Value.Str != "a" || key.ColonOffset != -1 {
		t.Fatalf("key = %+v", key)
	}
	if val.Type != NodeNumber || val.Offset != 6 || val.Length != 1 || val.Value.Num != "1" {
		t.Fatalf("val = %+v", val)
	}
}

func TestParseTreeNestedArray(t *testing.T) {
	root, _ := ParseTree(`{"a":[1,2]}`, nil)
	if root.Length != 11 {
		t.Fatalf("root length = %d", root.Length)
	}
	prop := root.Children[0]
	if prop.Offset != 1 || prop.Length != 9 || prop.ColonOffset != 4 {
		t.Fatalf("prop = %+v", prop)
	}
	arr := prop.Children[1]
	if arr.Type != NodeArray || arr.Offset != 5 || arr.Length != 5 || len(arr.Children) != 2 {
		t.Fatalf("arr = %+v", arr)
	}
	if arr.Children[0].Offset != 6 || arr.Children[1].Offset != 8 || arr.Children[1].Parent != arr {
		t.Fatalf("elements = %+v %+v", arr.Children[0], arr.Children[1])
	}
}

func TestParseTreeMissingValue(t *testing.T) {
	root, errs := ParseTree(`{"a":}`, nil)
	if len(errs) == 0 {
		t.Fatal("expected errors")
	}
	prop := root.Children[0]
	if prop.Length != 5 || len(prop.Children) != 1 {
		t.Fatalf("prop = %+v", prop)
	}
	if FindNodeAtLocation(root, []any{"a"}) != nil {
		t.Fatal("property without value must not be found")
	}
}

func TestParseTreeMultibyteOffsets(t *testing.T) {
	root, _ := ParseTree("{\"é\": 1}", nil)
	prop := root.Children[0]
	if prop.Children[0].Length != 4 || prop.ColonOffset != 5 {
		t.Fatalf("prop = %+v key = %+v", prop, prop.Children[0])
	}
}

func TestFindNodeAtLocation(t *testing.T) {
	root, _ := ParseTree(`{"a": {"b": [10, 20]}, "c": "x"}`, nil)
	tests := []struct {
		name string
		path []any
		want string // marshalled value, "" for nil
	}{
		{"empty path", nil, `{"a":{"b":[10,20]},"c":"x"}`},
		{"nested", []any{"a", "b", 1}, `20`},
		{"string", []any{"c"}, `"x"`},
		{"missing key", []any{"z"}, ""},
		{"index on object", []any{0}, ""},
		{"key on array", []any{"a", "b", "x"}, ""},
		{"index out of range", []any{"a", "b", 2}, ""},
		{"negative index", []any{"a", "b", -1}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			n := FindNodeAtLocation(root, tc.path)
			if tc.want == "" {
				if n != nil {
					t.Fatalf("got %+v, want nil", n)
				}
				return
			}
			if n == nil {
				t.Fatal("got nil")
			}
			if got := Marshal(GetNodeValue(n)); got != tc.want {
				t.Fatalf("value = %s, want %s", got, tc.want)
			}
		})
	}
	if FindNodeAtLocation(nil, []any{"a"}) != nil {
		t.Fatal("nil root must give nil")
	}
	n := FindNodeAtLocation(root, []any{"a", "b", 0})
	if n.Offset != 13 || n.Length != 2 {
		t.Fatalf("node = %+v", n)
	}
}

func TestGetNodeValueDuplicateKeys(t *testing.T) {
	root, _ := ParseTree(`{"a": 1, "b": 2, "a": 3}`, nil)
	if got := Marshal(GetNodeValue(root)); got != `{"a":3,"b":2}` {
		t.Fatalf("got %s", got)
	}
}

func TestValueGet(t *testing.T) {
	v, _ := Parse(`{"a": 1}`, nil)
	if x, ok := v.Get("a"); !ok || x.Num != "1" {
		t.Fatalf("Get(a) = %v, %v", x, ok)
	}
	if _, ok := v.Get("b"); ok {
		t.Fatal("Get(b) should be absent")
	}
	if _, ok := NewArray().Get("a"); ok {
		t.Fatal("Get on array should be absent")
	}
}

func TestMarshalEscapes(t *testing.T) {
	got := Marshal(NewString("<>&\x00\x1f\x7f\"\\ "))
	want := "\"<>&\\u0000\\u001f\x7f\\\"\\\\ \""
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestMarshalIndent(t *testing.T) {
	v := NewObject(
		Member{"a", NewNumber("1")},
		Member{"b", NewArray(NewBool(true), NewNull(), NewString("x"))},
		Member{"c", NewObject()},
		Member{"d", NewArray()},
		Member{"e", NewObject(Member{"f", NewArray(NewObject(Member{"g", NewNumber("1.50")}))})},
	)
	want := `{
  "a": 1,
  "b": [
    true,
    null,
    "x"
  ],
  "c": {},
  "d": [],
  "e": {
    "f": [
      {
        "g": 1.50
      }
    ]
  }
}`
	if got := MarshalIndent(v, "  "); got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if got := MarshalIndent(NewObject(Member{"a", NewArray(NewNumber("1"))}), "\t"); got != "{\n\t\"a\": [\n\t\t1\n\t]\n}" {
		t.Fatalf("tab indent: %q", got)
	}
}
