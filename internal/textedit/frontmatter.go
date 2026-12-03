package textedit

import (
	"errors"
	"strings"
)

// FrontmatterValue is a frontmatter key as found by GetFrontmatter.
type FrontmatterValue struct {
	// Present reports whether the key exists in the frontmatter.
	Present bool
	// Value is Raw with surrounding matching quotes removed.
	Value string
	// Raw is the value as written, trimmed, used to restore it exactly.
	Raw string
}

// splitFrontmatter returns the lines and the index of the closing fence.
func splitFrontmatter(text string) (lines []string, end int, ok bool) {
	lines = strings.Split(text, "\n")
	if lines[0] != "---" {
		return nil, 0, false
	}
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			return lines, i, true
		}
	}
	return nil, 0, false
}

func frontmatterLine(lines []string, end int, key string) int {
	for i := 1; i < end; i++ {
		if strings.HasPrefix(lines[i], key+":") {
			return i
		}
	}
	return -1
}

// Unquote trims raw and removes one pair of matching surrounding quotes.
func Unquote(raw string) string {
	v := jsTrim(raw)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// GetFrontmatter looks up key in the frontmatter of text.
func GetFrontmatter(text, key string) FrontmatterValue {
	lines, end, ok := splitFrontmatter(text)
	if !ok {
		return FrontmatterValue{}
	}
	i := frontmatterLine(lines, end, key)
	if i < 0 {
		return FrontmatterValue{}
	}
	raw := jsTrim(lines[i][len(key)+1:])
	return FrontmatterValue{Present: true, Value: Unquote(raw), Raw: raw}
}

// SetFrontmatter sets key to value in the frontmatter of text, or deletes the
// key line when value is nil. A new key is added before the closing fence.
// It fails when text has no frontmatter.
func SetFrontmatter(text, key string, value *string) (string, error) {
	lines, end, ok := splitFrontmatter(text)
	if !ok {
		return "", errors.New("file has no frontmatter")
	}
	i := frontmatterLine(lines, end, key)
	switch {
	case value == nil:
		if i >= 0 {
			lines = append(lines[:i], lines[i+1:]...)
		}
	case i >= 0:
		lines[i] = key + ": " + *value
	default:
		// Append before the closing fence: inserting mid-way could split a multi-line value.
		lines = append(lines[:end], append([]string{key + ": " + *value}, lines[end:]...)...)
	}
	return strings.Join(lines, "\n"), nil
}
