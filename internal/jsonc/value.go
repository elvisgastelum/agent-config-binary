package jsonc

import (
	"strconv"
	"strings"
)

// Kind is the type of a Value.
type Kind int

const (
	Null Kind = iota
	Bool
	Number
	String
	Array
	Object
)

// Value is an ordered JSON value. Numbers keep their literal text.
type Value struct {
	Kind    Kind
	Bool    bool
	Num     string // number literal exactly as written, e.g. "1e3", "10.50"
	Str     string
	Items   []*Value
	Members []Member
}

// Member is one key/value pair of an object, in insertion order.
type Member struct {
	Key   string
	Value *Value
}

func NewNull() *Value             { return &Value{Kind: Null} }
func NewBool(b bool) *Value       { return &Value{Kind: Bool, Bool: b} }
func NewNumber(lit string) *Value { return &Value{Kind: Number, Num: lit} }
func NewString(s string) *Value   { return &Value{Kind: String, Str: s} }
func NewArray(items ...*Value) *Value {
	return &Value{Kind: Array, Items: items}
}
func NewObject(members ...Member) *Value {
	return &Value{Kind: Object, Members: members}
}

// Get returns the value of key in an object.
func (v *Value) Get(key string) (*Value, bool) {
	if v == nil || v.Kind != Object {
		return nil, false
	}
	for _, m := range v.Members {
		if m.Key == key {
			return m.Value, true
		}
	}
	return nil, false
}

// set assigns key with JS semantics: an existing key keeps its position and
// takes the new value.
func (v *Value) set(key string, val *Value) {
	for i := range v.Members {
		if v.Members[i].Key == key {
			v.Members[i].Value = val
			return
		}
	}
	v.Members = append(v.Members, Member{Key: key, Value: val})
}

// Marshal is compact, like JSON.stringify(v): insertion order kept, numbers
// written as their literal, no HTML escaping. A nil value marshals as null.
func Marshal(v *Value) string {
	var b strings.Builder
	write(&b, v, "", 0)
	return b.String()
}

// MarshalIndent is like JSON.stringify(v, null, indent).
func MarshalIndent(v *Value, indent string) string {
	var b strings.Builder
	write(&b, v, indent, 0)
	return b.String()
}

func write(b *strings.Builder, v *Value, indent string, depth int) {
	if v == nil {
		b.WriteString("null")
		return
	}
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
		if v.Num == "" {
			b.WriteString("0")
		} else {
			b.WriteString(v.Num)
		}
	case String:
		writeString(b, v.Str)
	case Array:
		if len(v.Items) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, it := range v.Items {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, indent, depth+1)
			write(b, it, indent, depth+1)
		}
		newline(b, indent, depth)
		b.WriteByte(']')
	case Object:
		if len(v.Members) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, m := range v.Members {
			if i > 0 {
				b.WriteByte(',')
			}
			newline(b, indent, depth+1)
			writeString(b, m.Key)
			b.WriteByte(':')
			if indent != "" {
				b.WriteByte(' ')
			}
			write(b, m.Value, indent, depth+1)
		}
		newline(b, indent, depth)
		b.WriteByte('}')
	}
}

func newline(b *strings.Builder, indent string, depth int) {
	if indent == "" {
		return
	}
	b.WriteByte('\n')
	for i := 0; i < depth; i++ {
		b.WriteString(indent)
	}
}

const hexDigits = "0123456789abcdef"

// writeString escapes exactly like JSON.stringify: everything but ", \ and
// control characters is written raw (including <, >, & and U+2028/2029).
func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			b.WriteString(`\"`)
		case c == '\\':
			b.WriteString(`\\`)
		case c == '\b':
			b.WriteString(`\b`)
		case c == '\f':
			b.WriteString(`\f`)
		case c == '\n':
			b.WriteString(`\n`)
		case c == '\r':
			b.WriteString(`\r`)
		case c == '\t':
			b.WriteString(`\t`)
		case c < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0xf])
		case c == 0xED && i+2 < len(s) && s[i+1] >= 0xA0 && s[i+1] <= 0xBF:
			// WTF-8 lone surrogate: JSON.stringify prints it as an escape.
			r := rune(c&0x0F)<<12 | rune(s[i+1]&0x3F)<<6 | rune(s[i+2]&0x3F)
			b.WriteString(`\u`)
			b.WriteString(strconv.FormatInt(int64(r), 16))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
}
