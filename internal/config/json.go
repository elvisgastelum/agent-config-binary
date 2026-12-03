package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// kind tags the JSON type of a decoded value.
type kind int

const (
	kindNull kind = iota
	kindBool
	kindNumber
	kindString
	kindArray
	kindObject
)

// value is a decoded JSON value that keeps object key order, which encoding/json maps lose.
type value struct {
	kind kind
	str  string
	num  float64
	arr  []value
	keys []string
	obj  map[string]value
}

// get returns the member of an object value; it reports false for any other kind.
func (v value) get(key string) (value, bool) {
	if v.kind != kindObject {
		return value{}, false
	}
	m, ok := v.obj[key]
	return m, ok
}

func (v value) isString() bool { return v.kind == kindString }

// decodeDocument decodes exactly one JSON value, rejecting trailing data like JSON.parse.
func decodeDocument(data []byte) (value, error) {
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return value{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return value{}, errors.New("config: trailing data after JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (value, error) {
	tok, err := dec.Token()
	if err != nil {
		return value{}, err
	}
	switch t := tok.(type) {
	case nil:
		return value{kind: kindNull}, nil
	case bool:
		return value{kind: kindBool}, nil
	case string:
		return value{kind: kindString, str: t}, nil
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return value{}, err
		}
		return value{kind: kindNumber, num: f}, nil
	case json.Delim:
		if t == '[' {
			return decodeArray(dec)
		}
		return decodeObject(dec)
	}
	return value{}, fmt.Errorf("config: unexpected JSON token %v", tok)
}

func decodeArray(dec *json.Decoder) (value, error) {
	v := value{kind: kindArray, arr: []value{}}
	for dec.More() {
		item, err := decodeValue(dec)
		if err != nil {
			return value{}, err
		}
		v.arr = append(v.arr, item)
	}
	if _, err := dec.Token(); err != nil {
		return value{}, err
	}
	return v, nil
}

// decodeObject follows JS duplicate-key rules: the first key's position, the last value.
func decodeObject(dec *json.Decoder) (value, error) {
	v := value{kind: kindObject, obj: map[string]value{}}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return value{}, err
		}
		key, ok := keyTok.(string)
		if !ok {
			return value{}, errors.New("config: object key is not a string")
		}
		member, err := decodeValue(dec)
		if err != nil {
			return value{}, err
		}
		if _, seen := v.obj[key]; !seen {
			v.keys = append(v.keys, key)
		}
		v.obj[key] = member
	}
	if _, err := dec.Token(); err != nil {
		return value{}, err
	}
	return v, nil
}

// floorMinLines converts a JSON number to a minLines value, reporting false for the values
// the port deliberately leaves at the default: not finite, or above 2^53 where a float64
// no longer holds every integer (JS would print such values in exponent form).
func floorMinLines(n float64) (int, bool) {
	f := math.Floor(n)
	if math.IsInf(f, 0) || math.IsNaN(f) || f > 1<<53 {
		return 0, false
	}
	return int(f), true
}

// out is a node of the output tree that render prints like JSON.stringify(v, null, 2).
type out struct {
	kind    kind
	str     string
	num     int
	items   []out
	members []member
}

type member struct {
	key string
	val out
}

func outString(s string) out   { return out{kind: kindString, str: s} }
func outInt(n int) out         { return out{kind: kindNumber, num: n} }
func outArray(items []out) out { return out{kind: kindArray, items: items} }
func outObject(m []member) out { return out{kind: kindObject, members: m} }

func (o out) render(b *strings.Builder, depth int) {
	switch o.kind {
	case kindString:
		writeString(b, o.str)
	case kindNumber:
		b.WriteString(strconv.Itoa(o.num))
	case kindArray:
		if len(o.items) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, item := range o.items {
			indent(b, depth+1)
			item.render(b, depth+1)
			if i < len(o.items)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		indent(b, depth)
		b.WriteByte(']')
	case kindObject:
		if len(o.members) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, m := range o.members {
			indent(b, depth+1)
			writeString(b, m.key)
			b.WriteString(": ")
			m.val.render(b, depth+1)
			if i < len(o.members)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		indent(b, depth)
		b.WriteByte('}')
	}
}

func indent(b *strings.Builder, depth int) {
	for range depth {
		b.WriteString("  ")
	}
}

// writeString writes s as JSON.stringify does: only quote, backslash and control characters
// are escaped; <, >, &, U+2028, U+2029, DEL and non-ASCII stay literal.
func writeString(b *strings.Builder, s string) {
	const hex = "0123456789abcdef"
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r < 0x20:
			b.WriteString(`\u00`)
			b.WriteByte(hex[r>>4])
			b.WriteByte(hex[r&0xf])
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}
