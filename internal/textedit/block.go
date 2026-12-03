package textedit

import (
	"strings"
	"unicode"
)

// BlockBegin opens the managed block written by agent-config.
const BlockBegin = "<!-- BEGIN agent-config: managed by agent-config, edits inside this block are overwritten -->"

// BlockEnd closes the managed block written by agent-config.
const BlockEnd = "<!-- END agent-config -->"

// LegacyBlockBegin opens the managed block written before the rename to agent-config.
const LegacyBlockBegin = "<!-- BEGIN model-ladder: managed by model-ladder, edits inside this block are overwritten -->"

// LegacyBlockEnd closes the managed block written before the rename to agent-config.
const LegacyBlockEnd = "<!-- END model-ladder -->"

// Markers is an ordered list of begin/end marker pairs. The first pair is the
// one written; the rest are older pairs that are still found and replaced.
type Markers [][2]string

// DefaultMarkers returns the current markers followed by the legacy ones.
func DefaultMarkers() Markers {
	return Markers{{BlockBegin, BlockEnd}, {LegacyBlockBegin, LegacyBlockEnd}}
}

// CommentStyle selects the comment syntax of a block's markers.
type CommentStyle string

const (
	// HTML marks blocks with HTML comments, for Markdown files.
	HTML CommentStyle = "html"
	// Hash marks blocks with hash comments, for TOML files.
	Hash CommentStyle = "hash"
)

// BlockMarkers returns the begin and end markers of an item's managed block.
func BlockMarkers(id string, style CommentStyle) [2]string {
	note := "managed by agent-config, edits inside this block are overwritten"
	if style == HTML {
		return [2]string{
			"<!-- BEGIN agent-config:" + id + ": " + note + " -->",
			"<!-- END agent-config:" + id + " -->",
		}
	}
	return [2]string{
		"# BEGIN agent-config:" + id + ": " + note,
		"# END agent-config:" + id,
	}
}

// jsTrim trims like JavaScript String.prototype.trim.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r != '\u0085' && (unicode.IsSpace(r) || r == '\uFEFF')
	})
}

// findBlock returns the byte range of the managed block under the first pair
// of markers that has both ends in text.
func findBlock(text string, m Markers) (begin, end int, ok bool) {
	if m == nil {
		m = DefaultMarkers()
	}
	for _, p := range m {
		b := strings.Index(text, p[0])
		if b < 0 {
			continue
		}
		e := strings.Index(text[b:], p[1])
		if e < 0 {
			continue
		}
		return b, b + e + len(p[1]), true
	}
	return 0, 0, false
}

// HasBlock reports whether text holds a managed block under m (nil means DefaultMarkers).
func HasBlock(text string, m Markers) bool {
	_, _, ok := findBlock(text, m)
	return ok
}

// StripBlock removes the managed block and the blank lines around it, leaving
// the rest of text separated by one blank line. Text without a block is returned unchanged.
func StripBlock(text string, m Markers) string {
	b, e, ok := findBlock(text, m)
	if !ok {
		return text
	}
	before := strings.TrimRight(text[:b], "\n")
	after := strings.TrimLeft(text[e:], "\n")
	if before == "" {
		return after
	}
	if after != "" {
		return before + "\n\n" + after
	}
	return before + "\n"
}

// WithBlock writes content as the managed block, in place when text already
// holds one under m and appended after a blank line otherwise. The block is
// always written with the first pair of m (the current markers when m is empty),
// so a block under older markers is rewritten with the current ones.
func WithBlock(text, content string, m Markers) string {
	if m == nil {
		m = DefaultMarkers()
	}
	pair := [2]string{BlockBegin, BlockEnd}
	if len(m) > 0 {
		pair = m[0]
	}
	block := pair[0] + "\n" + jsTrim(content) + "\n" + pair[1] + "\n"
	if b, e, ok := findBlock(text, m); ok {
		tail := strings.TrimPrefix(text[e:], "\n")
		return text[:b] + block + tail
	}
	if jsTrim(text) == "" {
		return block
	}
	return strings.TrimRight(text, "\n") + "\n\n" + block
}

// BlockConflict reports whether the user already defines line (compared after
// trimming each line of text) outside a managed block, in which case the
// block must not be written. It is false for an empty line or when text
// already holds a block under m.
func BlockConflict(text string, m Markers, line string) bool {
	if line == "" || HasBlock(text, m) {
		return false
	}
	for _, l := range strings.Split(text, "\n") {
		if jsTrim(l) == line {
			return true
		}
	}
	return false
}
