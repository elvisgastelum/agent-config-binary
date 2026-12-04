package manifest

import (
	"strconv"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Prev is the value a json-set or frontmatter op replaced.
type Prev struct {
	Present bool
	// Value is nil when the "value" member is omitted.
	Value *jsonc.Value
}

// ReplacedLink is a symlink an install replaced with a file.
type ReplacedLink struct {
	Path, Target string
}

// Record is one installed change (the TypeScript ManifestRecord). Optional fields are nil
// when absent; a nil slice is absent and an empty non-nil slice is a present `[]`.
type Record struct {
	Kind            Kind
	Runtime         tiers.Runtime
	Component       string
	Path            string
	Label           string
	Item            *string
	Sha             *string
	Backup          *string
	CreatedFile     *bool
	CreatedDirs     []string
	Pointer         []string
	Key             *string
	Value           *jsonc.Value
	Prev            *Prev
	ExistingDepth   *int
	Event           *string
	Command         *string
	Args            []string
	HookCreated     *HookCreated
	TrailingNewline *bool
	ReplacedLinks   []ReplacedLink
	Markers         Markers
	Version         *string

	loaded   bool
	order    []string                // member keys as loaded, in order
	raw      map[string]*jsonc.Value // members unknown or not losslessly decodable
	typedReq map[string]bool         // required members decoded into their typed field
}

// field maps one record member onto its typed field.
type field struct {
	key      string
	required bool
	// decode sets the typed field from v, reporting whether v had the expected shape.
	decode func(*Record, *jsonc.Value) bool
	// encode returns the typed field as a value; nil when an optional field is unset.
	encode func(*Record) *jsonc.Value
}

func reqStr[T ~string](key string, p func(*Record) *T) field {
	return field{
		key: key, required: true,
		decode: func(r *Record, v *jsonc.Value) bool {
			if v.Kind != jsonc.String {
				return false
			}
			*p(r) = T(v.Str)
			return true
		},
		encode: func(r *Record) *jsonc.Value { return jsonc.NewString(string(*p(r))) },
	}
}

func optStr[T ~string](key string, p func(*Record) **T) field {
	return field{
		key: key,
		decode: func(r *Record, v *jsonc.Value) bool {
			if v.Kind != jsonc.String {
				return false
			}
			s := T(v.Str)
			*p(r) = &s
			return true
		},
		encode: func(r *Record) *jsonc.Value {
			if s := *p(r); s != nil {
				return jsonc.NewString(string(*s))
			}
			return nil
		},
	}
}

func optBool(key string, p func(*Record) **bool) field {
	return field{
		key: key,
		decode: func(r *Record, v *jsonc.Value) bool {
			if v.Kind != jsonc.Bool {
				return false
			}
			b := v.Bool
			*p(r) = &b
			return true
		},
		encode: func(r *Record) *jsonc.Value {
			if b := *p(r); b != nil {
				return jsonc.NewBool(*b)
			}
			return nil
		},
	}
}

func strSlice(key string, p func(*Record) *[]string) field {
	return field{
		key: key,
		decode: func(r *Record, v *jsonc.Value) bool {
			s, ok := decodeStrings(v)
			if ok {
				*p(r) = s
			}
			return ok
		},
		encode: func(r *Record) *jsonc.Value {
			if s := *p(r); s != nil {
				return encodeStrings(s)
			}
			return nil
		},
	}
}

func decodeStrings(v *jsonc.Value) ([]string, bool) {
	if v.Kind != jsonc.Array {
		return nil, false
	}
	out := make([]string, 0, len(v.Items))
	for _, it := range v.Items {
		if it.Kind != jsonc.String {
			return nil, false
		}
		out = append(out, it.Str)
	}
	return out, true
}

func encodeStrings(s []string) *jsonc.Value {
	items := make([]*jsonc.Value, len(s))
	for i, x := range s {
		items[i] = jsonc.NewString(x)
	}
	return jsonc.NewArray(items...)
}

func object(v *jsonc.Value, keys ...string) bool {
	if v.Kind != jsonc.Object || len(v.Members) != len(keys) {
		return false
	}
	for i, k := range keys {
		if v.Members[i].Key != k {
			return false
		}
	}
	return true
}

func decodePrev(v *jsonc.Value) (*Prev, bool) {
	if v.Kind != jsonc.Object || len(v.Members) == 0 || len(v.Members) > 2 {
		return nil, false
	}
	if v.Members[0].Key != "present" || v.Members[0].Value.Kind != jsonc.Bool {
		return nil, false
	}
	p := &Prev{Present: v.Members[0].Value.Bool}
	if len(v.Members) == 2 {
		if v.Members[1].Key != "value" {
			return nil, false
		}
		p.Value = v.Members[1].Value
	}
	return p, true
}

func encodePrev(p *Prev) *jsonc.Value {
	members := []jsonc.Member{{Key: "present", Value: jsonc.NewBool(p.Present)}}
	if p.Value != nil {
		members = append(members, jsonc.Member{Key: "value", Value: normalize(p.Value)})
	}
	return jsonc.NewObject(members...)
}

func decodeLinks(v *jsonc.Value) ([]ReplacedLink, bool) {
	if v.Kind != jsonc.Array {
		return nil, false
	}
	out := make([]ReplacedLink, 0, len(v.Items))
	for _, it := range v.Items {
		if !object(it, "path", "target") ||
			it.Members[0].Value.Kind != jsonc.String || it.Members[1].Value.Kind != jsonc.String {
			return nil, false
		}
		out = append(out, ReplacedLink{Path: it.Members[0].Value.Str, Target: it.Members[1].Value.Str})
	}
	return out, true
}

func decodeMarkers(v *jsonc.Value) (Markers, bool) {
	if v.Kind != jsonc.Array {
		return nil, false
	}
	out := make(Markers, 0, len(v.Items))
	for _, it := range v.Items {
		if it.Kind != jsonc.Array || len(it.Items) != 2 ||
			it.Items[0].Kind != jsonc.String || it.Items[1].Kind != jsonc.String {
			return nil, false
		}
		out = append(out, [2]string{it.Items[0].Str, it.Items[1].Str})
	}
	return out, true
}

// fields lists the record members in TypeScript declaration order, which is the order new
// members are written in.
var fields = []field{
	reqStr("kind", func(r *Record) *Kind { return &r.Kind }),
	reqStr("runtime", func(r *Record) *tiers.Runtime { return &r.Runtime }),
	reqStr("component", func(r *Record) *string { return &r.Component }),
	reqStr("path", func(r *Record) *string { return &r.Path }),
	reqStr("label", func(r *Record) *string { return &r.Label }),
	optStr("item", func(r *Record) **string { return &r.Item }),
	optStr("sha", func(r *Record) **string { return &r.Sha }),
	optStr("backup", func(r *Record) **string { return &r.Backup }),
	optBool("createdFile", func(r *Record) **bool { return &r.CreatedFile }),
	strSlice("createdDirs", func(r *Record) *[]string { return &r.CreatedDirs }),
	strSlice("pointer", func(r *Record) *[]string { return &r.Pointer }),
	optStr("key", func(r *Record) **string { return &r.Key }),
	{
		key:    "value",
		decode: func(r *Record, v *jsonc.Value) bool { r.Value = v; return true },
		encode: func(r *Record) *jsonc.Value {
			if r.Value == nil {
				return nil
			}
			return normalize(r.Value)
		},
	},
	{
		key: "prev",
		decode: func(r *Record, v *jsonc.Value) bool {
			p, ok := decodePrev(v)
			if ok {
				r.Prev = p
			}
			return ok
		},
		encode: func(r *Record) *jsonc.Value {
			if r.Prev == nil {
				return nil
			}
			return encodePrev(r.Prev)
		},
	},
	{
		key: "existingDepth",
		decode: func(r *Record, v *jsonc.Value) bool {
			if v.Kind != jsonc.Number {
				return false
			}
			n, err := strconv.Atoi(v.Num)
			if err != nil {
				return false
			}
			r.ExistingDepth = &n
			return true
		},
		encode: func(r *Record) *jsonc.Value {
			if r.ExistingDepth == nil {
				return nil
			}
			return jsonc.NewNumber(strconv.Itoa(*r.ExistingDepth))
		},
	},
	optStr("event", func(r *Record) **string { return &r.Event }),
	optStr("command", func(r *Record) **string { return &r.Command }),
	strSlice("args", func(r *Record) *[]string { return &r.Args }),
	optStr("hookCreated", func(r *Record) **HookCreated { return &r.HookCreated }),
	optBool("trailingNewline", func(r *Record) **bool { return &r.TrailingNewline }),
	{
		key: "replacedLinks",
		decode: func(r *Record, v *jsonc.Value) bool {
			l, ok := decodeLinks(v)
			if ok {
				r.ReplacedLinks = l
			}
			return ok
		},
		encode: func(r *Record) *jsonc.Value {
			if r.ReplacedLinks == nil {
				return nil
			}
			items := make([]*jsonc.Value, len(r.ReplacedLinks))
			for i, l := range r.ReplacedLinks {
				items[i] = jsonc.NewObject(
					jsonc.Member{Key: "path", Value: jsonc.NewString(l.Path)},
					jsonc.Member{Key: "target", Value: jsonc.NewString(l.Target)},
				)
			}
			return jsonc.NewArray(items...)
		},
	},
	{
		key: "markers",
		decode: func(r *Record, v *jsonc.Value) bool {
			m, ok := decodeMarkers(v)
			if ok {
				r.Markers = m
			}
			return ok
		},
		encode: func(r *Record) *jsonc.Value {
			if r.Markers == nil {
				return nil
			}
			items := make([]*jsonc.Value, len(r.Markers))
			for i, m := range r.Markers {
				items[i] = encodeStrings(m[:])
			}
			return jsonc.NewArray(items...)
		},
	},
	optStr("version", func(r *Record) **string { return &r.Version }),
}

var fieldByKey = func() map[string]field {
	m := make(map[string]field, len(fields))
	for _, f := range fields {
		m[f.key] = f
	}
	return m
}()

// decodeRecord builds a Record from an ordered object. A member is decoded into its typed
// field only when encoding it again gives the same text; anything else is kept as loaded.
func decodeRecord(obj *jsonc.Value) *Record {
	r := &Record{loaded: true, raw: map[string]*jsonc.Value{}, typedReq: map[string]bool{}}
	for _, m := range obj.Members {
		r.order = append(r.order, m.Key)
		f, known := fieldByKey[m.Key]
		if !known || !lossless(f, m.Value) {
			r.raw[m.Key] = m.Value
			continue
		}
		f.decode(r, m.Value)
		if f.required {
			r.typedReq[m.Key] = true
		}
	}
	return r
}

func lossless(f field, v *jsonc.Value) bool {
	scratch := &Record{}
	if !f.decode(scratch, v) {
		return false
	}
	enc := f.encode(scratch)
	return enc != nil && jsonc.MarshalIndent(enc, "  ") == jsonc.MarshalIndent(v, "  ")
}

// set reports whether the typed field f is written.
func (r *Record) set(f field) (*jsonc.Value, bool) {
	v := f.encode(r)
	if !f.required {
		return v, v != nil
	}
	if !r.loaded || r.typedReq[f.key] {
		return v, true
	}
	return v, v.Str != ""
}

// SetOrder sets the member order used when the record is saved; fields set but not listed follow in declaration order.
func (r *Record) SetOrder(keys ...string) { r.order = append([]string(nil), keys...) }

// JSON returns the record as the manifest writes it.
func (r *Record) JSON() *jsonc.Value { return r.toValue() }

// toValue encodes the record: loaded members in their loaded order, then newly set fields
// in declaration order.
func (r *Record) toValue() *jsonc.Value {
	var members []jsonc.Member
	inOrder := make(map[string]bool, len(r.order))
	for _, k := range r.order {
		inOrder[k] = true
		if f, known := fieldByKey[k]; known {
			if v, ok := r.set(f); ok {
				members = append(members, jsonc.Member{Key: k, Value: v})
				continue
			}
		}
		if v, ok := r.raw[k]; ok {
			members = append(members, jsonc.Member{Key: k, Value: v})
		}
	}
	for _, f := range fields {
		if inOrder[f.key] {
			continue
		}
		if v, ok := r.set(f); ok {
			members = append(members, jsonc.Member{Key: f.key, Value: v})
		}
	}
	return jsonc.NewObject(members...)
}
