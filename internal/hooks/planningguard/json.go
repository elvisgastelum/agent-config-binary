package planningguard

import (
	"encoding/json"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// parseJSON is JSON.parse: one JSON value with only JSON whitespace around it. It decodes to
// the shapes encoding/json gives an `any` (map[string]any, []any, string, bool, nil), with
// numbers kept as json.Number, so one too large for a float64 (JSON.parse makes it Infinity)
// still parses. Invalid UTF-8 and lone surrogate escapes become U+FFFD; a later duplicate key
// wins.
//
// It keeps its own stack instead of recursing: encoding/json refuses input nested deeper than
// 10000 levels, which JSON.parse accepts, and a hook input it could not parse would let the
// call through where the TypeScript guard denies it.
func parseJSON(data []byte) (any, bool) {
	p := jsonParser{b: data}
	v, ok := p.parse()
	if !ok {
		return nil, false
	}
	p.space()
	return v, p.i == len(p.b)
}

type jsonParser struct {
	b []byte
	i int
}

// jsonFrame is an open object or array.
type jsonFrame struct {
	obj   map[string]any
	arr   []any
	key   string
	isObj bool
}

func (p *jsonParser) space() {
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case ' ', '\t', '\n', '\r':
			p.i++
		default:
			return
		}
	}
}

// peek is the next byte after whitespace, or 0 at the end.
func (p *jsonParser) peek() byte {
	p.space()
	if p.i == len(p.b) {
		return 0
	}
	return p.b[p.i]
}

// key reads an object key and its colon.
func (p *jsonParser) key() (string, bool) {
	if p.peek() != '"' {
		return "", false
	}
	k, ok := p.str()
	if !ok || p.peek() != ':' {
		return "", false
	}
	p.i++
	return k, true
}

func (p *jsonParser) parse() (any, bool) {
	var stack []*jsonFrame
	for {
		// Read one value, or open a container and go on to its first value.
		var v any
		switch c := p.peek(); {
		case c == '{':
			p.i++
			if p.peek() == '}' {
				p.i++
				v = map[string]any{}
				break
			}
			k, ok := p.key()
			if !ok {
				return nil, false
			}
			stack = append(stack, &jsonFrame{obj: map[string]any{}, key: k, isObj: true})
			continue
		case c == '[':
			p.i++
			if p.peek() == ']' {
				p.i++
				v = []any{}
				break
			}
			stack = append(stack, &jsonFrame{arr: []any{}})
			continue
		case c == '"':
			s, ok := p.str()
			if !ok {
				return nil, false
			}
			v = s
		case c == 't' || c == 'f' || c == 'n':
			var ok bool
			if v, ok = p.literal(); !ok {
				return nil, false
			}
		case c == '-' || (c >= '0' && c <= '9'):
			n, ok := p.number()
			if !ok {
				return nil, false
			}
			v = n
		default:
			return nil, false
		}
		// Store the value in its container, closing every container that ends here.
		for {
			if len(stack) == 0 {
				return v, true
			}
			top := stack[len(stack)-1]
			if top.isObj {
				top.obj[top.key] = v
			} else {
				top.arr = append(top.arr, v)
			}
			c := p.peek()
			if c == ',' {
				p.i++
				if top.isObj {
					k, ok := p.key()
					if !ok {
						return nil, false
					}
					top.key = k
				}
				break
			}
			if (top.isObj && c == '}') || (!top.isObj && c == ']') {
				p.i++
				stack = stack[:len(stack)-1]
				if top.isObj {
					v = top.obj
				} else {
					v = top.arr
				}
				continue
			}
			return nil, false
		}
	}
}

func (p *jsonParser) literal() (any, bool) {
	for _, lit := range []struct {
		text  string
		value any
	}{{"true", true}, {"false", false}, {"null", nil}} {
		if strings.HasPrefix(string(p.b[p.i:min(p.i+5, len(p.b))]), lit.text) {
			p.i += len(lit.text)
			return lit.value, true
		}
	}
	return nil, false
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// number reads -?(0|[1-9][0-9]*)(\.[0-9]+)?([eE][+-]?[0-9]+)?.
func (p *jsonParser) number() (json.Number, bool) {
	start := p.i
	digits := func() bool {
		from := p.i
		for p.i < len(p.b) && isDigit(p.b[p.i]) {
			p.i++
		}
		return p.i > from
	}
	if p.b[p.i] == '-' {
		p.i++
	}
	if p.i < len(p.b) && p.b[p.i] == '0' {
		p.i++
	} else if !digits() {
		return "", false
	}
	if p.i < len(p.b) && p.b[p.i] == '.' {
		p.i++
		if !digits() {
			return "", false
		}
	}
	if p.i < len(p.b) && (p.b[p.i] == 'e' || p.b[p.i] == 'E') {
		p.i++
		if p.i < len(p.b) && (p.b[p.i] == '+' || p.b[p.i] == '-') {
			p.i++
		}
		if !digits() {
			return "", false
		}
	}
	return json.Number(p.b[start:p.i]), true
}

func hex4(b []byte) (rune, bool) {
	if len(b) < 4 {
		return 0, false
	}
	var r rune
	for _, c := range b[:4] {
		r <<= 4
		switch {
		case c >= '0' && c <= '9':
			r |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			r |= rune(c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			r |= rune(c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return r, true
}

// str reads a JSON string at p.i (its opening quote).
func (p *jsonParser) str() (string, bool) {
	p.i++
	var sb strings.Builder
	for p.i < len(p.b) {
		c := p.b[p.i]
		switch {
		case c == '"':
			p.i++
			return sb.String(), true
		case c < 0x20:
			return "", false
		case c == '\\':
			if p.i+1 >= len(p.b) {
				return "", false
			}
			esc := p.b[p.i+1]
			p.i += 2
			switch esc {
			case '"', '\\', '/':
				sb.WriteByte(esc)
			case 'b':
				sb.WriteByte('\b')
			case 'f':
				sb.WriteByte('\f')
			case 'n':
				sb.WriteByte('\n')
			case 'r':
				sb.WriteByte('\r')
			case 't':
				sb.WriteByte('\t')
			case 'u':
				r, ok := hex4(p.b[p.i:])
				if !ok {
					return "", false
				}
				p.i += 4
				if utf16.IsSurrogate(r) {
					low := rune(-1)
					if p.i+1 < len(p.b) && p.b[p.i] == '\\' && p.b[p.i+1] == 'u' {
						if l, ok := hex4(p.b[p.i+2:]); ok {
							low = l
						}
					}
					if pair := utf16.DecodeRune(r, low); pair != utf8.RuneError {
						p.i += 6
						r = pair
					} else {
						r = utf8.RuneError
					}
				}
				sb.WriteRune(r)
			default:
				return "", false
			}
		case c < utf8.RuneSelf:
			sb.WriteByte(c)
			p.i++
		default:
			r, size := utf8.DecodeRune(p.b[p.i:])
			sb.WriteRune(r)
			p.i += size
		}
	}
	return "", false
}
