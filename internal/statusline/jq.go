package statusline

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
)

// value is one JSON value with object members kept in input order, as jq keeps them.
type value struct {
	kind    byte // 'n' null, 'b' bool, 'f' number, 's' string, 'a' array, 'o' object
	boolean bool
	str     string // string contents, or the number literal
	items   []*value
	keys    []string
}

// parseStream decodes the whitespace-separated JSON values in data, stopping at the first
// value that does not parse, as jq does: the values before a parse error still count.
// jq skips a UTF-8 byte order mark at the start of its input.
func parseStream(data []byte) []*value {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var vals []*value
	for {
		v, err := parseValue(dec)
		if err != nil {
			return vals
		}
		vals = append(vals, v)
	}
}

func parseValue(dec *json.Decoder) (*value, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case nil:
		return &value{kind: 'n'}, nil
	case bool:
		return &value{kind: 'b', boolean: t}, nil
	case json.Number:
		return &value{kind: 'f', str: string(t)}, nil
	case string:
		return &value{kind: 's', str: t}, nil
	case json.Delim:
		switch t {
		case '[':
			v := &value{kind: 'a'}
			for dec.More() {
				item, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				v.items = append(v.items, item)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return v, nil
		case '{':
			v := &value{kind: 'o'}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				item, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				// A repeated key keeps its first position and takes the last value.
				if i := indexOf(v.keys, key); i >= 0 {
					v.items[i] = item
				} else {
					v.keys = append(v.keys, key)
					v.items = append(v.items, item)
				}
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return v, nil
		}
	}
	return nil, errors.New("unexpected token")
}

func indexOf(keys []string, key string) int {
	for i, k := range keys {
		if k == key {
			return i
		}
	}
	return -1
}

// field evaluates the jq path .k1.k2... on v; ok is false where jq errors (indexing a
// value that is neither an object nor null).
func field(v *value, path ...string) (*value, bool) {
	for _, k := range path {
		switch v.kind {
		case 'n':
		case 'o':
			if i := indexOf(v.keys, k); i >= 0 {
				v = v.items[i]
				continue
			}
			v = &value{kind: 'n'}
		default:
			return nil, false
		}
	}
	return v, true
}

// query is `jq -r "<path> // empty"` over input, captured by bash command substitution:
// each result printed on its own line, NUL bytes dropped and trailing newlines trimmed.
func query(vals []*value, path ...string) string {
	var b strings.Builder
	for _, in := range vals {
		v, ok := field(in, path...)
		if !ok || v.kind == 'n' || (v.kind == 'b' && !v.boolean) {
			continue
		}
		if v.kind == 's' {
			b.WriteString(v.str)
		} else {
			writeJSON(&b, v, 0)
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(strings.ReplaceAll(b.String(), "\x00", ""), "\n")
}

// writeJSON writes v as jq prints it: two-space indent, numbers as jq canonicalizes them.
func writeJSON(w io.StringWriter, v *value, depth int) {
	indent := func(d int) { _, _ = w.WriteString("\n" + strings.Repeat("  ", d)) }
	switch v.kind {
	case 'n':
		_, _ = w.WriteString("null")
	case 'b':
		_, _ = w.WriteString(strconv.FormatBool(v.boolean))
	case 'f':
		_, _ = w.WriteString(canonicalNumber(v.str))
	case 's':
		writeString(w, v.str)
	case 'a', 'o':
		open, closing := "[", "]"
		if v.kind == 'o' {
			open, closing = "{", "}"
		}
		_, _ = w.WriteString(open)
		if len(v.items) == 0 {
			_, _ = w.WriteString(closing)
			return
		}
		for i, item := range v.items {
			if i > 0 {
				_, _ = w.WriteString(",")
			}
			indent(depth + 1)
			if v.kind == 'o' {
				writeString(w, v.keys[i])
				_, _ = w.WriteString(": ")
			}
			writeJSON(w, item, depth+1)
		}
		indent(depth)
		_, _ = w.WriteString(closing)
	}
}

// writeString writes s as a jq string literal: only ", \, control characters and DEL are
// escaped.
func writeString(w io.StringWriter, s string) {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 || r == 0x7f {
				b.WriteString(`\u00`)
				b.WriteString(strconv.FormatInt(int64(r)>>4, 16))
				b.WriteString(strconv.FormatInt(int64(r)&0xf, 16))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	_, _ = w.WriteString(b.String())
}

// canonicalNumber prints a JSON number literal as jq 1.8 does: the decNumber
// to-scientific-string of the literal's coefficient and exponent.
func canonicalNumber(lit string) string {
	sign := ""
	if strings.HasPrefix(lit, "-") {
		sign, lit = "-", lit[1:]
	}
	mant, exp := lit, 0
	if i := strings.IndexAny(lit, "eE"); i >= 0 {
		mant = lit[:i]
		e, err := strconv.Atoi(strings.TrimPrefix(lit[i+1:], "+"))
		if err != nil {
			return sign + lit
		}
		exp = e
	}
	digits := mant
	if i := strings.IndexByte(mant, '.'); i >= 0 {
		digits = mant[:i] + mant[i+1:]
		exp -= len(mant) - i - 1
	}
	digits = strings.TrimLeft(digits, "0")
	if digits == "" {
		digits = "0"
	}
	adjusted := exp + len(digits) - 1
	if exp <= 0 && adjusted >= -6 {
		if exp == 0 {
			return sign + digits
		}
		point := len(digits) + exp
		if point > 0 {
			return sign + digits[:point] + "." + digits[point:]
		}
		return sign + "0." + strings.Repeat("0", -point) + digits
	}
	s := digits[:1]
	if len(digits) > 1 {
		s += "." + digits[1:]
	}
	if adjusted >= 0 {
		return sign + s + "E+" + strconv.Itoa(adjusted)
	}
	return sign + s + "E" + strconv.Itoa(adjusted)
}
