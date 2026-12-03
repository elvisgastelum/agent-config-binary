package jsonc

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// isJSSpace reports whether r matches JS \s.
func isJSSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// FormatFor matches the file's own indentation (port of formatFor): the first
// line whose leading spaces/tabs are followed by a non-whitespace character.
func FormatFor(text string) FormattingOptions {
	indent := "  "
	lineStart := true
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if lineStart && (r == ' ' || r == '\t') {
			j := i
			for j < len(text) && (text[j] == ' ' || text[j] == '\t') {
				j++
			}
			if j < len(text) {
				next, _ := utf8.DecodeRuneInString(text[j:])
				if !isJSSpace(next) {
					indent = text[i:j]
					break
				}
			}
			// A failed run cannot match from a later start in the same run.
			i = j
			lineStart = false
			continue
		}
		lineStart = r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
		i += size
	}
	tabs := strings.HasPrefix(indent, "\t")
	tabSize := len(indent)
	if tabs {
		tabSize = 1
	}
	return FormattingOptions{InsertSpaces: !tabs, TabSize: tabSize, EOL: "\n"}
}

// ParseJSON is parseJson: comments and trailing commas allowed, any error fails.
func ParseJSON(name, text string) (*Value, error) {
	v, errs := Parse(text, &ParseOptions{AllowTrailingComma: true})
	if len(errs) > 0 {
		return nil, errors.New(name + " is not valid JSON; fix it and re-run.") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
	}
	return v, nil
}

func arrayIndex(s string) (int, bool) {
	if s == "" || len(s) > 10 || (len(s) > 1 && s[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil || n >= 4294967295 {
		return 0, false
	}
	return int(n), true
}

// GetAt follows pointer through objects and arrays using plain JSON own-member
// semantics: "__proto__" is an ordinary member and an array index must be a
// canonical index below the length. It does not emulate JS prototype lookup;
// PruneParents has its own for that.
func GetAt(root *Value, pointer []string) (*Value, bool) {
	node := root
	for _, seg := range pointer {
		if node == nil {
			return nil, false
		}
		switch node.Kind {
		case Object:
			next, ok := node.Get(seg)
			if !ok {
				return nil, false
			}
			node = next
		case Array:
			i, ok := arrayIndex(seg)
			if !ok || i >= len(node.Items) {
				return nil, false
			}
			node = node.Items[i]
		default:
			return nil, false
		}
	}
	return node, true
}

// Own property names read with node v26.14.0:
// Object.getOwnPropertyNames(Array.prototype) and (Object.prototype).
var arrayProtoNames = stringSet(
	"at", "concat", "constructor", "copyWithin", "entries", "every", "fill", "filter", "find",
	"findIndex", "findLast", "findLastIndex", "flat", "flatMap", "forEach", "includes", "indexOf",
	"join", "keys", "lastIndexOf", "length", "map", "pop", "push", "reduce", "reduceRight",
	"reverse", "shift", "slice", "some", "sort", "splice", "toLocaleString", "toReversed",
	"toSorted", "toSpliced", "toString", "unshift", "values", "with",
)

var objectProtoNames = stringSet(
	"__defineGetter__", "__defineSetter__", "__lookupGetter__", "__lookupSetter__", "__proto__",
	"constructor", "hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable", "toLocaleString",
	"toString", "valueOf",
)

func stringSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// jsRef is a JS value reached while walking a pointer: a parsed object or
// array, Object.prototype, Array.prototype, or a non-object (primitive,
// function, null).
type jsRef struct {
	kind  jsRefKind
	value *Value
}

type jsRefKind int

const (
	refNonObject jsRefKind = iota
	refParsed
	refObjProto
	refArrProto
)

func refOf(v *Value) jsRef {
	if v != nil && (v.Kind == Object || v.Kind == Array) {
		return jsRef{kind: refParsed, value: v}
	}
	return jsRef{}
}

// protoOf is the prototype of a parsed object: the __proto__ member when it is
// an object, array or null (null: no prototype), else Object.prototype.
func protoOf(obj *Value) (jsRef, bool) {
	if m, ok := obj.Get("__proto__"); ok && m != nil {
		switch m.Kind {
		case Object, Array:
			return jsRef{kind: refParsed, value: m}, true
		case Null:
			return jsRef{}, false
		}
	}
	return jsRef{kind: refObjProto}, true
}

// jsIn models `seg in ref` and `ref[seg]`: whether seg is found and what it is.
func jsIn(ref jsRef, seg string) (jsRef, bool) {
	switch ref.kind {
	case refParsed:
		v := ref.value
		if v.Kind == Array {
			if i, ok := arrayIndex(seg); ok && i < len(v.Items) {
				return refOf(v.Items[i]), true
			}
			if seg == "__proto__" {
				return jsRef{kind: refArrProto}, true
			}
			if seg == "length" {
				return jsRef{}, true
			}
			return jsIn(jsRef{kind: refArrProto}, seg)
		}
		if seg != "__proto__" {
			if m, ok := v.Get(seg); ok {
				return refOf(m), true
			}
		}
		proto, has := protoOf(v)
		if seg == "__proto__" {
			return proto, has
		}
		if !has {
			return jsRef{}, false
		}
		return jsIn(proto, seg)
	case refArrProto:
		if seg == "__proto__" {
			return jsRef{kind: refObjProto}, true
		}
		if arrayProtoNames[seg] {
			return jsRef{}, true
		}
		return jsIn(jsRef{kind: refObjProto}, seg)
	case refObjProto:
		return jsRef{}, objectProtoNames[seg]
	}
	return jsRef{}, false
}

// jsLookup is getAt over the JS value jsonc-parser builds, where prototype
// semantics leak in. It reports whether the path is present, whether the found
// value is a non-null object, and whether that object has no own enumerable keys.
func jsLookup(root *Value, pointer []string) (present, isObject, empty bool) {
	node := refOf(root)
	for _, seg := range pointer {
		if node.kind == refNonObject {
			return false, false, false
		}
		next, ok := jsIn(node, seg)
		if !ok {
			return false, false, false
		}
		node = next
	}
	switch node.kind {
	case refParsed:
		v := node.value
		if v.Kind == Array {
			return true, true, len(v.Items) == 0
		}
		for _, m := range v.Members {
			if m.Key != "__proto__" {
				return true, true, false
			}
		}
		return true, true, true
	case refObjProto, refArrProto:
		return true, true, true
	}
	return true, false, false
}

// SetJSON is setJson: a nil value removes the path.
func SetJSON(text string, path []any, value *Value) (string, error) {
	f := FormatFor(text)
	edits, err := Modify(text, path, value, ModificationOptions{Formatting: &f})
	if err != nil {
		return "", err
	}
	return ApplyEdits(text, edits)
}

// PruneParents removes the now-empty parent objects created for a key.
func PruneParents(text string, pointer []string, keepDepth int) (string, error) {
	out := text
	for depth := len(pointer) - 1; depth > keepDepth; depth-- {
		parent := pointer[:depth]
		root, err := ParseJSON("json", out)
		if err != nil {
			return "", err
		}
		present, isObject, empty := jsLookup(root, parent)
		if !present || !isObject || !empty {
			break
		}
		path := make([]any, len(parent))
		for i, s := range parent {
			path[i] = s
		}
		out, err = SetJSON(out, path, nil)
		if err != nil {
			return "", err
		}
	}
	return out, nil
}

func lineIndent(text string, offset int) string {
	if offset > len(text) {
		offset = len(text)
	}
	if offset < 0 {
		offset = 0
	}
	start := strings.LastIndex(text[:offset], "\n") + 1
	end := start
	for end < len(text) && (text[end] == ' ' || text[end] == '\t') {
		end++
	}
	return text[start:end]
}

// AppendToArray appends a compact value to an existing array, leaving every
// other byte as it was.
func AppendToArray(text string, path []any, value *Value) (string, error) {
	root, _ := ParseTree(text, nil)
	node := FindNodeAtLocation(root, path)
	if node == nil || node.Type != NodeArray {
		return "", errors.New("expected an array")
	}
	js := "undefined"
	if value != nil {
		js = Marshal(value)
	}
	items := node.Children
	if len(items) == 0 {
		indent := lineIndent(text, node.Offset)
		f := FormatFor(text)
		unit := "\t"
		if f.InsertSpaces {
			unit = strings.Repeat(" ", f.TabSize)
		}
		at := node.Offset + 1
		return sub(text, 0, at) + "\n" + indent + unit + js + "\n" + indent + sub(text, node.Offset+node.Length-1, len(text)), nil
	}
	last := items[len(items)-1]
	end := last.Offset + last.Length
	sameLine := !strings.Contains(sub(text, node.Offset, last.Offset), "\n")
	sep := ", "
	if !sameLine {
		sep = ",\n" + lineIndent(text, last.Offset)
	}
	return sub(text, 0, end) + sep + js + sub(text, end, len(text)), nil
}

// RemoveFromArray removes one array element and its separating comma, leaving
// every other byte as it was.
func RemoveFromArray(text string, path []any, index int) string {
	root, _ := ParseTree(text, nil)
	node := FindNodeAtLocation(root, path)
	if node == nil || index < 0 || index >= len(node.Children) {
		return text
	}
	items := node.Children
	item := items[index]
	if len(items) == 1 {
		return sub(text, 0, node.Offset+1) + sub(text, node.Offset+node.Length-1, len(text))
	}
	if index > 0 {
		prev := items[index-1]
		from := prev.Offset + prev.Length
		return sub(text, 0, from) + sub(text, item.Offset+item.Length, len(text))
	}
	next := items[1]
	return sub(text, 0, item.Offset) + sub(text, next.Offset, len(text))
}

// DeepEqual compares by JSON.stringify output.
func DeepEqual(a, b *Value) bool { return CanonicalJSON(a) == CanonicalJSON(b) }

// CanonicalJSON prints what JSON.stringify prints for the JS value parsed from v.
func CanonicalJSON(v *Value) string {
	if v == nil {
		return "undefined"
	}
	var b strings.Builder
	writeCanonical(&b, v)
	return b.String()
}

func writeCanonical(b *strings.Builder, v *Value) {
	switch v.Kind {
	case Null:
		b.WriteString("null")
	case Bool:
		if v.Bool {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case Number:
		b.WriteString(jsNumber(v.Num))
	case String:
		writeString(b, v.Str)
	case Array:
		b.WriteByte('[')
		for i, it := range v.Items {
			if i > 0 {
				b.WriteByte(',')
			}
			if it == nil {
				b.WriteString("null")
			} else {
				writeCanonical(b, it)
			}
		}
		b.WriteByte(']')
	case Object:
		var idx, rest []Member
		for _, m := range v.Members {
			if m.Key == "__proto__" {
				continue
			}
			if _, ok := arrayIndex(m.Key); ok {
				idx = append(idx, m)
			} else {
				rest = append(rest, m)
			}
		}
		sort.SliceStable(idx, func(i, j int) bool {
			x, _ := arrayIndex(idx[i].Key)
			y, _ := arrayIndex(idx[j].Key)
			return x < y
		})
		b.WriteByte('{')
		for i, m := range append(idx, rest...) {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, m.Key)
			b.WriteByte(':')
			if m.Value == nil {
				b.WriteString("null")
			} else {
				writeCanonical(b, m.Value)
			}
		}
		b.WriteByte('}')
	}
}

// jsNumber prints a literal like JSON.stringify(Number(lit)).
func jsNumber(lit string) string {
	f, err := strconv.ParseFloat(lit, 64)
	if err != nil {
		var ne *strconv.NumError
		if !errors.As(err, &ne) || !errors.Is(ne.Err, strconv.ErrRange) {
			return "null"
		}
	}
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return "null"
	}
	if f == 0 {
		return "0"
	}
	sign := ""
	if f < 0 {
		sign = "-"
		f = -f
	}
	s := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expStr, _ := strings.Cut(s, "e")
	exp, _ := strconv.Atoi(expStr)
	digits := strings.Replace(mant, ".", "", 1)
	k := len(digits)
	n := exp + 1
	var out string
	switch {
	case k <= n && n <= 21:
		out = digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		out = digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		out = "0." + strings.Repeat("0", -n) + digits
	default:
		e := n - 1
		es := "+"
		if e < 0 {
			es = "-"
			e = -e
		}
		if k == 1 {
			out = digits + "e" + es + strconv.Itoa(e)
		} else {
			out = digits[:1] + "." + digits[1:] + "e" + es + strconv.Itoa(e)
		}
	}
	return sign + out
}
