// Package config holds the user's saved choices so re-running (or installing from a
// script) reproduces them. It ports src/config.ts: loading keeps what is recognized over
// the defaults and saving writes the same bytes as JSON.stringify(config, null, 2).
package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// DefaultMinLines is the default line count above which reads go to the ladder.
const DefaultMinLines = 350

// LadderItem is the catalog item that says which runtimes get the ladder.
const LadderItem = "model-ladder"

// Components lists the ladder's installable components in display order.
var Components = []string{"agents", "skill", "instructions", "read-guard", "review-models"}

// Item is a catalog item the config may name.
type Item struct {
	ID       string
	UserOnly bool
}

// Items mirrors CATALOG ids/userOnly in src/catalog.ts until a catalog package owns them.
var Items = []Item{
	{ID: "model-ladder", UserOnly: true},
	{ID: "kaneo"},
	{ID: "commit"},
	{ID: "continue"},
	{ID: "brief"},
	{ID: "planning"},
	{ID: "t3-code-integration"},
	{ID: "figma-source-of-truth"},
	{ID: "statusline", UserOnly: true},
	{ID: "bypass-permissions", UserOnly: true},
	{ID: "fix-claude-code-permissions", UserOnly: true},
}

// RenamedItems maps catalog items saved under their old id to the new one. Only the saved
// entry is renamed: the manifest keeps the old item's records, which a full re-apply undoes
// as retired while it installs the new ones.
var RenamedItems = map[string]string{"kick-off": "brief"}

// Options is the catalog knowledge Parse checks saved entries against.
type Options struct {
	Items   []Item
	Renames map[string]string
}

// DefaultOptions returns the real item list and rename table.
func DefaultOptions() Options { return Options{Items: Items, Renames: RenamedItems} }

// Setting is one catalog setting.
type Setting struct{ Key, Value string }

// Settings is an ordered list of settings; order is what gets saved.
type Settings []Setting

// Get returns the value of key.
func (s Settings) Get(key string) (string, bool) {
	for _, e := range s {
		if e.Key == key {
			return e.Value, true
		}
	}
	return "", false
}

// Set replaces the value of key in place, or appends it.
func (s *Settings) Set(key, value string) {
	for i := range *s {
		if (*s)[i].Key == key {
			(*s)[i].Value = value
			return
		}
	}
	*s = append(*s, Setting{Key: key, Value: value})
}

// Entry is a catalog item to install, at user scope or in one project.
type Entry struct {
	Item string
	// Project is the absolute project directory; empty means user scope.
	Project  string
	Runtimes []tiers.Runtime
	Settings Settings
}

// Config is the ladder's settings; which runtimes get it is its model-ladder catalog entry.
type Config struct {
	// Version is always 1.
	Version     int
	Components  []string
	Tiers       map[tiers.Runtime]tiers.TierMap
	ReviewTiers map[tiers.ReviewLens]tiers.Tier
	MinLines    int
	// Catalog lists the items to install.
	Catalog []Entry
}

// Default returns the config used when nothing is saved.
func Default() Config {
	c := Config{
		Version:     1,
		Components:  slices.Clone(Components),
		Tiers:       map[tiers.Runtime]tiers.TierMap{},
		ReviewTiers: map[tiers.ReviewLens]tiers.Tier{},
		MinLines:    DefaultMinLines,
		Catalog:     []Entry{},
	}
	for _, r := range tiers.Runtimes {
		c.Tiers[r] = tiers.DefaultTierMap(r)
	}
	for k, v := range tiers.DefaultReviewTiers {
		c.ReviewTiers[k] = v
	}
	return c
}

// Load reads the saved config at path over the defaults, dropping anything unrecognized.
func Load(path string) (Config, error) { return LoadWith(path, DefaultOptions()) }

// LoadWith is Load with explicit catalog options. An unreadable or invalid file yields the
// defaults; a file holding JSON null is an error, as the TypeScript loader throws on it.
func LoadWith(path string, opts Options) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Default(), nil
	}
	return Parse(data, opts)
}

// Parse applies saved JSON bytes over the defaults.
func Parse(data []byte, opts Options) (Config, error) {
	config := Default()
	raw, err := decodeDocument(data)
	if err != nil {
		return config, nil
	}
	if raw.kind == kindNull {
		return Config{}, errors.New("config: cannot read properties of null")
	}
	if raw.kind != kindObject {
		return config, nil
	}

	if v, ok := raw.get("components"); ok && v.kind == kindArray {
		config.Components = []string{}
		for _, c := range v.arr {
			if c.isString() && slices.Contains(Components, c.str) {
				config.Components = append(config.Components, c.str)
			}
		}
	}

	if savedTiers, ok := raw.get("tiers"); ok {
		for _, runtime := range tiers.Runtimes {
			byTier, ok := savedTiers.get(string(runtime))
			if !ok {
				continue
			}
			for _, tier := range tiers.Tiers {
				saved, ok := byTier.get(string(tier))
				if !ok || saved.kind != kindObject {
					continue
				}
				tm := config.Tiers[runtime][tier]
				if m, ok := saved.get("model"); ok && m.isString() {
					tm.Model = m.str
				}
				if e, ok := saved.get("effort"); ok && e.isString() && slices.Contains(tiers.Efforts, tiers.Effort(e.str)) {
					tm.Effort = tiers.Effort(e.str)
				}
				config.Tiers[runtime][tier] = tm
			}
		}
	}

	if rt, ok := raw.get("reviewTiers"); ok && rt.kind == kindObject {
		for _, lens := range rt.keys {
			tier := rt.obj[lens]
			if tiers.IsReviewLens(lens) && tier.isString() && tiers.IsTier(tier.str) {
				config.ReviewTiers[tiers.ReviewLens(lens)] = tiers.Tier(tier.str)
			}
		}
	}

	// A minLines above 2^53 or not finite keeps the default: a deliberate limit of the port.
	if v, ok := raw.get("minLines"); ok && v.kind == kindNumber && v.num > 0 {
		if n, ok := floorMinLines(v.num); ok {
			config.MinLines = n
		}
	}

	if v, ok := raw.get("catalog"); ok && v.kind == kindArray {
		for _, e := range v.arr {
			if entry, ok := parseEntry(e, opts); ok {
				config.Catalog = append(config.Catalog, entry)
			}
		}
	}

	// Before 0.5.0 the ladder's runtimes were saved on their own; they become its catalog entry.
	legacy := []tiers.Runtime{}
	if v, ok := raw.get("runtimes"); ok && v.kind == kindArray {
		legacy = runtimesOf(v)
	}
	if len(legacy) > 0 && !slices.ContainsFunc(config.Catalog, func(e Entry) bool { return e.Item == LadderItem }) {
		config.Catalog = slices.Insert(config.Catalog, 0, Entry{Item: LadderItem, Runtimes: legacy, Settings: Settings{}})
	}
	return config, nil
}

// runtimesOf keeps the array elements that are runtime names, in order.
func runtimesOf(v value) []tiers.Runtime {
	rts := []tiers.Runtime{}
	for _, r := range v.arr {
		if r.isString() && tiers.IsRuntime(r.str) {
			rts = append(rts, tiers.Runtime(r.str))
		}
	}
	return rts
}

// parseEntry returns a saved catalog entry, or false when it names an unknown item or is
// malformed.
func parseEntry(raw value, opts Options) (Entry, bool) {
	itemVal, ok := raw.get("item")
	if !ok || !itemVal.isString() {
		return Entry{}, false
	}
	id := itemVal.str
	if renamed, ok := opts.Renames[id]; ok {
		id = renamed
	}
	idx := slices.IndexFunc(opts.Items, func(i Item) bool { return i.ID == id })
	if idx < 0 {
		return Entry{}, false
	}
	item := opts.Items[idx]
	entry := Entry{Item: item.ID, Runtimes: []tiers.Runtime{}, Settings: Settings{}}
	if p, ok := raw.get("project"); ok {
		if !p.isString() || !filepath.IsAbs(p.str) || item.UserOnly {
			return Entry{}, false
		}
		entry.Project = p.str
	}
	if r, ok := raw.get("runtimes"); ok && r.kind == kindArray {
		entry.Runtimes = runtimesOf(r)
	}
	if s, ok := raw.get("settings"); ok {
		entry.Settings = settingsOf(s)
	}
	return entry, true
}

// settingsOf mirrors Object.entries(settings ?? {}) filtered to string values.
func settingsOf(v value) Settings {
	var entries Settings
	switch v.kind {
	case kindObject:
		for _, k := range v.keys {
			// TS assigns settings[k] on a plain {}, so a "__proto__" key sets the prototype and is dropped.
			if k == "__proto__" {
				continue
			}
			if m := v.obj[k]; m.isString() {
				entries = append(entries, Setting{Key: k, Value: m.str})
			}
		}
	case kindArray:
		for i, m := range v.arr {
			if m.isString() {
				entries = append(entries, Setting{Key: strconv.Itoa(i), Value: m.str})
			}
		}
	case kindString:
		// A string yields one entry per UTF-16 code unit. Only the BMP is ported: a string
		// holding a non-BMP rune (a surrogate pair in JS) yields no settings, a deliberate limit.
		i := 0
		for _, r := range v.str {
			if r > 0xFFFF {
				return Settings{}
			}
			entries = append(entries, Setting{Key: strconv.Itoa(i), Value: string(r)})
			i++
		}
	}
	return orderKeys(entries)
}

// orderKeys orders keys as a JS object enumerates them: array-index keys first in ascending
// numeric order, then the rest in insertion order.
func orderKeys(entries Settings) Settings {
	ordered := Settings{}
	var indexed Settings
	var rest Settings
	for _, e := range entries {
		if _, ok := arrayIndex(e.Key); ok {
			indexed = append(indexed, e)
		} else {
			rest = append(rest, e)
		}
	}
	sort.SliceStable(indexed, func(i, j int) bool {
		a, _ := arrayIndex(indexed[i].Key)
		b, _ := arrayIndex(indexed[j].Key)
		return a < b
	})
	ordered = append(ordered, indexed...)
	return append(ordered, rest...)
}

// arrayIndex reports whether key is a canonical array index: a decimal integer from 0 to
// 2^32-2 without leading zeros.
func arrayIndex(key string) (uint64, bool) {
	if key == "" || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	for i := 0; i < len(key); i++ {
		if key[i] < '0' || key[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseUint(key, 10, 64)
	if err != nil || n > 1<<32-2 {
		return 0, false
	}
	return n, true
}

// Marshal renders the config exactly as JSON.stringify(config, null, 2) plus a newline.
func (c Config) Marshal() []byte {
	comps := []out{}
	for _, comp := range c.Components {
		comps = append(comps, outString(comp))
	}
	tierMembers := []member{}
	for _, r := range tiers.Runtimes {
		perTier := []member{}
		for _, t := range tiers.Tiers {
			tm := c.Tiers[r][t]
			perTier = append(perTier, member{string(t), outObject([]member{
				{"model", outString(tm.Model)},
				{"effort", outString(string(tm.Effort))},
			})})
		}
		tierMembers = append(tierMembers, member{string(r), outObject(perTier)})
	}
	reviewMembers := []member{}
	for _, l := range tiers.ReviewLenses {
		reviewMembers = append(reviewMembers, member{string(l), outString(string(c.ReviewTiers[l]))})
	}
	catalog := []out{}
	for _, e := range c.Catalog {
		m := []member{{"item", outString(e.Item)}}
		if e.Project != "" {
			m = append(m, member{"project", outString(e.Project)})
		}
		rts := []out{}
		for _, r := range e.Runtimes {
			rts = append(rts, outString(string(r)))
		}
		settings := []member{}
		for _, s := range e.Settings {
			settings = append(settings, member{s.Key, outString(s.Value)})
		}
		m = append(m, member{"runtimes", outArray(rts)}, member{"settings", outObject(settings)})
		catalog = append(catalog, outObject(m))
	}
	doc := outObject([]member{
		{"version", outInt(c.Version)},
		{"components", outArray(comps)},
		{"tiers", outObject(tierMembers)},
		{"reviewTiers", outObject(reviewMembers)},
		{"minLines", outInt(c.MinLines)},
		{"catalog", outArray(catalog)},
	})
	var b strings.Builder
	doc.render(&b, 0)
	b.WriteByte('\n')
	return []byte(b.String())
}

// Save writes the config to path, creating its directory. It overwrites in place, as the
// TypeScript writeFileSync does, rather than replacing the file atomically.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	return os.WriteFile(path, c.Marshal(), 0o666)
}
