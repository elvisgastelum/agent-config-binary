package manifest

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

// FormatVersion is the "version" every saved manifest carries.
const FormatVersion = 1

// Manifest is the installed-state file (the TypeScript Manifest).
type Manifest struct {
	Records []*Record
}

// Load reads the manifest like the TypeScript loadManifest. A file that cannot be read or
// is empty gives an empty manifest; invalid JSON, a null document or a null record is an
// error. Values are normalized as JSON.parse followed by JSON.stringify would. Known
// divergence: invalid UTF-8 is kept as is, where Node decodes it to U+FFFD.
func Load(file string) (*Manifest, error) {
	data, err := os.ReadFile(file)
	if err != nil || len(data) == 0 {
		return &Manifest{Records: []*Record{}}, nil
	}
	root, errs := jsonc.Parse(string(data), &jsonc.ParseOptions{DisallowComments: true})
	if len(errs) > 0 {
		return nil, fmt.Errorf("%s: invalid JSON (error code %d at offset %d)", file, errs[0].Error, errs[0].Offset)
	}
	if root == nil {
		return nil, fmt.Errorf("%s: invalid JSON", file)
	}
	if root.Kind == jsonc.Null {
		return nil, fmt.Errorf("%s: manifest is null", file)
	}
	m := &Manifest{Records: []*Record{}}
	list, _ := root.Get("records")
	if list == nil || list.Kind != jsonc.Array {
		return m, nil
	}
	for i, el := range list.Items {
		// A number spreads to no members in JS even when it overflows to Infinity, so it is
		// spread before normalizing turns it into null.
		if el.Kind != jsonc.Number {
			el = normalize(el)
		}
		obj, err := spread(el)
		if err != nil {
			return nil, fmt.Errorf("%s: records[%d]: %w", file, i, err)
		}
		m.Records = append(m.Records, tag(obj))
	}
	return m, nil
}

// tag decodes a record and gives it the ladder item when it has no item member and is not a
// catalog record.
func tag(obj *jsonc.Value) *Record {
	r := decodeRecord(obj)
	_, hasItem := obj.Get("item")
	c, ok := obj.Get("component")
	catalog := ok && c.Kind == jsonc.String && c.Str == "catalog"
	if !hasItem && !catalog {
		item := LadderItem
		r.Item = &item
		r.order = append(r.order, "item")
	}
	return r
}

// spread returns the members JS `{...el}` would copy. A string gives one member per rune
// (JS uses UTF-16 code units, which differ only outside the BMP).
func spread(el *jsonc.Value) (*jsonc.Value, error) {
	switch el.Kind {
	case jsonc.Object:
		return el, nil
	case jsonc.Null:
		return nil, errors.New("record is null")
	case jsonc.Array:
		members := make([]jsonc.Member, len(el.Items))
		for i, it := range el.Items {
			members[i] = jsonc.Member{Key: strconv.Itoa(i), Value: it}
		}
		return jsonc.NewObject(members...), nil
	case jsonc.String:
		var members []jsonc.Member
		for i, c := range []rune(el.Str) {
			members = append(members, jsonc.Member{Key: strconv.Itoa(i), Value: jsonc.NewString(string(c))})
		}
		return jsonc.NewObject(members...), nil
	}
	return jsonc.NewObject(), nil
}

// normalize rewrites v as JSON.parse then JSON.stringify would: canonical number text and
// array-index keys first in ascending order.
func normalize(v *jsonc.Value) *jsonc.Value {
	switch v.Kind {
	case jsonc.Number:
		c := jsonc.CanonicalJSON(v)
		if c == "null" {
			return jsonc.NewNull()
		}
		return jsonc.NewNumber(c)
	case jsonc.Array:
		items := make([]*jsonc.Value, len(v.Items))
		for i, it := range v.Items {
			items[i] = normalize(it)
		}
		return jsonc.NewArray(items...)
	case jsonc.Object:
		var idx, rest []jsonc.Member
		for _, m := range v.Members {
			m.Value = normalize(m.Value)
			if _, ok := arrayIndex(m.Key); ok {
				idx = append(idx, m)
			} else {
				rest = append(rest, m)
			}
		}
		sort.SliceStable(idx, func(i, j int) bool {
			a, _ := arrayIndex(idx[i].Key)
			b, _ := arrayIndex(idx[j].Key)
			return a < b
		})
		return jsonc.NewObject(append(idx, rest...)...)
	}
	return v
}

// arrayIndex reports whether k is a canonical JS array index (0 to 2^32-2, no leading zeros).
func arrayIndex(k string) (uint64, bool) {
	if k == "" || (len(k) > 1 && k[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	if err != nil || n > math.MaxUint32-1 {
		return 0, false
	}
	return n, true
}

// Encode returns the exact text Save writes.
func Encode(m *Manifest) string {
	items := make([]*jsonc.Value, len(m.Records))
	for i, r := range m.Records {
		items[i] = r.toValue()
	}
	doc := jsonc.NewObject(
		jsonc.Member{Key: "version", Value: jsonc.NewNumber(strconv.Itoa(FormatVersion))},
		jsonc.Member{Key: "records", Value: jsonc.NewArray(items...)},
	)
	return jsonc.MarshalIndent(doc, "  ") + "\n"
}

// Save writes the manifest atomically, keeping the mode of an existing file and writing
// through a symlink.
func Save(file string, m *Manifest) error {
	return writeAtomic(file, Encode(m))
}

// writeAtomic ports the TypeScript writeAtomic: write a sibling temp file, then rename it
// over the (symlink-resolved) target.
func writeAtomic(file, text string) error {
	target := file
	var mode os.FileMode
	keep := false
	if real, err := filepath.EvalSymlinks(file); err == nil {
		if st, err := os.Stat(real); err == nil {
			target = real
			mode = st.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
			keep = true
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp := target + ".agent-config-tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o666); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if keep {
		if err := os.Chmod(tmp, mode); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
