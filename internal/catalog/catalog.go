// Package catalog is the core of the installable catalog: the item contract, where each
// runtime reads skills, agents and instructions, the agent renderer, the registry of items
// and composers, and the data behind `catalog --json`. It ports the core of src/catalog.ts;
// the items themselves register from their own packages.
package catalog

import (
	"strings"
	"unicode"

	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Context is what an item's Ops and a composer's Section render from.
type Context struct {
	Config config.Config
	Paths  paths.Paths
}

// Setting is one setting of a catalog item.
type Setting struct {
	Key string
	// Flag is the CLI flag that sets it, without dashes.
	Flag        string
	Message     string
	Placeholder string
	// Normalize returns the value to store, or false when the input is not valid.
	Normalize func(raw string) (string, bool)
	// Warning is a caution about a valid value, such as a URL without TLS; nil or "" means none.
	Warning func(value string) string
	// Choices are the only values it takes: the TUI offers them as a select and the CLI
	// refuses any other. Nil means any value Normalize accepts.
	Choices []string
	// Default is the value used when neither a flag, a saved entry nor this machine gives
	// one; nothing is asked. "" means none.
	Default string
}

// OneOf is a Setting's Normalize for a fixed list of values: trimmed, lower-cased, one of choices.
func OneOf(choices ...string) func(string) (string, bool) {
	return func(raw string) (string, bool) {
		value := strings.ToLower(jsTrim(raw))
		for _, c := range choices {
			if c == value {
				return value, true
			}
		}
		return "", false
	}
}

// SettingExample is what a setting's error and prompt show as an example: its choices, or
// its placeholder.
func SettingExample(s Setting) string {
	if s.Choices != nil {
		return "one of " + strings.Join(s.Choices, ", ")
	}
	return "a value like " + s.Placeholder
}

// Item is one installable catalog item.
type Item struct {
	ID, Title, Description string
	Settings               []Setting
	// UserOnly installs into each runtime's home config only; --project is refused.
	UserOnly bool
	// Runtimes are the only runtimes it supports; nil means all of them.
	Runtimes []tiers.Runtime
	// Discover returns setting values already configured on this machine, offered as
	// defaults; nil means nothing.
	Discover func(p paths.Paths) map[string]string
	// Ops plans the item's edits for one entry and runtime.
	Ops func(ctx Context, entry config.Entry, runtime tiers.Runtime) []manifest.Op
}

// Supports reports whether the item supports the runtime.
func (i Item) Supports(r tiers.Runtime) bool {
	if i.Runtimes == nil {
		return true
	}
	for _, x := range i.Runtimes {
		if x == r {
			return true
		}
	}
	return false
}

// EntryKey identifies an entry in the config and its ops in the manifest: "kaneo@user" or
// "kaneo@/repo". An empty project is user scope.
func EntryKey(item, project string) string {
	if project == "" {
		project = "user"
	}
	return item + "@" + project
}

// ParseEntryKey is the inverse of EntryKey: the item and project a key names, with project
// "" for user scope.
//
// It keeps the TypeScript quirk for a key with no "@": the scope is the whole key and the
// item is key.slice(0, -1), the key without its last character.
func ParseEntryKey(key string) (item, project string) {
	at := strings.Index(key, "@")
	scope := key
	if at >= 0 {
		scope = key[at+1:]
		item = key[:at]
	} else if key != "" {
		rs := []rune(key)
		item = string(rs[:len(rs)-1])
	}
	if scope == "user" {
		return item, ""
	}
	return item, scope
}

// ScopeLabel names a scope for messages: "project /repo" or "user".
func ScopeLabel(project string) string {
	if project != "" {
		return "project " + project
	}
	return "user"
}

// isJSSpace reports whether r is white space or a line terminator to JavaScript. It is
// unicode.IsSpace plus U+FEFF, minus U+0085, which JavaScript does not trim.
func isJSSpace(r rune) bool {
	if r == 0x85 {
		return false
	}
	return unicode.IsSpace(r) || r == 0xFEFF
}

// jsTrim is String.prototype.trim.
func jsTrim(s string) string { return strings.TrimFunc(s, isJSSpace) }

// jsTrimEnd is String.prototype.trimEnd.
func jsTrimEnd(s string) string { return strings.TrimRightFunc(s, isJSSpace) }
