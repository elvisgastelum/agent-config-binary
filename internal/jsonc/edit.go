package jsonc

import (
	"errors"
	"sort"
)

// ModificationOptions mirrors jsonc-parser's ModificationOptions.
type ModificationOptions struct {
	Formatting        *FormattingOptions
	IsArrayInsertion  bool
	GetInsertionIndex func(keys []string) int
}

func childAt(n *Node, i int) *Node {
	if i < 0 || i >= len(n.Children) {
		return nil
	}
	return n.Children[i]
}

func errUndefinedOffset() error {
	return errors.New("Cannot read properties of undefined (reading 'offset')") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
}

// Modify is the port of jsonc-parser's modify()/setProperty(). A nil value removes.
// Path segments are string (property) or int (array index, -1 appends).
func Modify(text string, path []any, value *Value, opts ModificationOptions) ([]Edit, error) {
	path = append([]any(nil), path...)
	root, _ := ParseTree(text, nil)
	var parent *Node
	var lastSegment any
	for len(path) > 0 {
		lastSegment = path[len(path)-1]
		path = path[:len(path)-1]
		parent = FindNodeAtLocation(root, path)
		if parent == nil && value != nil {
			if key, ok := lastSegment.(string); ok {
				value = NewObject(Member{Key: key, Value: value})
			} else {
				value = NewArray(value)
			}
		} else {
			break
		}
	}
	lastKey, isString := lastSegment.(string)
	lastIdx, isNumber := lastSegment.(int)

	if parent == nil {
		// empty document
		if value == nil {
			return nil, errors.New("Can not delete in empty document") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
		}
		offset, length := 0, 0
		if root != nil {
			offset, length = root.Offset, root.Length
		}
		return withFormatting(text, Edit{Offset: offset, Length: length, Content: Marshal(value)}, opts)
	} else if parent.Type == NodeObject && isString {
		existing := FindNodeAtLocation(parent, []any{lastKey})
		if existing != nil {
			if value == nil { // delete
				if existing.Parent == nil {
					return nil, errors.New("Malformed AST") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
				}
				propertyIndex := -1
				for i, c := range parent.Children {
					if c == existing.Parent {
						propertyIndex = i
						break
					}
				}
				var removeBegin int
				removeEnd := existing.Parent.Offset + existing.Parent.Length
				if propertyIndex > 0 {
					// remove the comma of the previous node
					previous := parent.Children[propertyIndex-1]
					removeBegin = previous.Offset + previous.Length
				} else {
					removeBegin = parent.Offset + 1
					if len(parent.Children) > 1 {
						// remove the comma of the next node
						removeEnd = parent.Children[1].Offset
					}
				}
				return withFormatting(text, Edit{Offset: removeBegin, Length: removeEnd - removeBegin}, opts)
			}
			// set value of existing property
			return withFormatting(text, Edit{Offset: existing.Offset, Length: existing.Length, Content: Marshal(value)}, opts)
		}
		if value == nil { // delete
			return []Edit{}, nil // property does not exist, nothing to do
		}
		newProperty := Marshal(NewString(lastKey)) + ": " + Marshal(value)
		index := len(parent.Children)
		if opts.GetInsertionIndex != nil {
			keys := make([]string, len(parent.Children))
			for i, p := range parent.Children {
				keys[i] = p.Children[0].Value.Str
			}
			index = opts.GetInsertionIndex(keys)
		}
		var edit Edit
		if index > 0 {
			previous := childAt(parent, index-1)
			if previous == nil {
				return nil, errUndefinedOffset()
			}
			edit = Edit{Offset: previous.Offset + previous.Length, Length: 0, Content: "," + newProperty}
		} else if len(parent.Children) == 0 {
			edit = Edit{Offset: parent.Offset + 1, Length: 0, Content: newProperty}
		} else {
			edit = Edit{Offset: parent.Offset + 1, Length: 0, Content: newProperty + ","}
		}
		return withFormatting(text, edit, opts)
	} else if parent.Type == NodeArray && isNumber {
		insertIndex := lastIdx
		n := len(parent.Children)
		if insertIndex == -1 {
			// Insert
			newProperty := "undefined" // JS: `${JSON.stringify(undefined)}`
			if value != nil {
				newProperty = Marshal(value)
			}
			var edit Edit
			if n == 0 {
				edit = Edit{Offset: parent.Offset + 1, Length: 0, Content: newProperty}
			} else {
				previous := parent.Children[n-1]
				edit = Edit{Offset: previous.Offset + previous.Length, Length: 0, Content: "," + newProperty}
			}
			return withFormatting(text, edit, opts)
		} else if value == nil && n >= 0 {
			// Removal
			removalIndex := lastIdx
			toRemove := childAt(parent, removalIndex)
			var edit Edit
			if n == 1 {
				// only item
				edit = Edit{Offset: parent.Offset + 1, Length: parent.Length - 2}
			} else if n-1 == removalIndex {
				// last item
				previous := parent.Children[removalIndex-1]
				offset := previous.Offset + previous.Length
				parentEndOffset := parent.Offset + parent.Length
				edit = Edit{Offset: offset, Length: parentEndOffset - 2 - offset}
			} else {
				if toRemove == nil {
					return nil, errUndefinedOffset()
				}
				edit = Edit{Offset: toRemove.Offset, Length: parent.Children[removalIndex+1].Offset - toRemove.Offset}
			}
			return withFormatting(text, edit, opts)
		} else if value != nil {
			var edit Edit
			newProperty := Marshal(value)
			if !opts.IsArrayInsertion && n > lastIdx {
				toModify := childAt(parent, lastIdx)
				if toModify == nil {
					return nil, errUndefinedOffset()
				}
				edit = Edit{Offset: toModify.Offset, Length: toModify.Length, Content: newProperty}
			} else if n == 0 || lastIdx == 0 {
				content := newProperty + ","
				if n == 0 {
					content = newProperty
				}
				edit = Edit{Offset: parent.Offset + 1, Length: 0, Content: content}
			} else {
				index := lastIdx
				if lastIdx > n {
					index = n
				}
				previous := childAt(parent, index-1)
				if previous == nil {
					return nil, errUndefinedOffset()
				}
				edit = Edit{Offset: previous.Offset + previous.Length, Length: 0, Content: "," + newProperty}
			}
			return withFormatting(text, edit, opts)
		}
		verb := "modify"
		if value == nil {
			verb = "remove"
		} else if opts.IsArrayInsertion {
			verb = "insert"
		}
		return nil, errors.New("Can not " + verb + " Array index " + itoa(insertIndex) + " as length is not sufficient") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
	}
	what := "property"
	if !isNumber {
		what = "index"
	}
	return nil, errors.New("Can not add " + what + " to parent of type " + string(parent.Type)) //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b []byte
	for i > 0 {
		b = append([]byte{byte('0' + i%10)}, b...)
		i /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

func withFormatting(text string, edit Edit, opts ModificationOptions) ([]Edit, error) {
	if opts.Formatting == nil {
		return []Edit{edit}, nil
	}
	// apply the edit
	newText := applyEdit(text, edit)

	// format the new text
	begin := edit.Offset
	end := edit.Offset + len(edit.Content)
	if edit.Length == 0 || len(edit.Content) == 0 { // insert or remove
		for begin > 0 && !isEOL(newText, begin-1) {
			begin--
		}
		for end < len(newText) && !isEOL(newText, end) {
			end++
		}
	}
	fo := *opts.Formatting
	fo.KeepLines = false
	edits, sawUndefined := format(newText, &Range{Offset: begin, Length: end - begin}, fo)

	if sawUndefined {
		return nil, errors.New("Cannot read properties of undefined (reading 'length')") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
	}

	// apply the formatting edits and track the begin and end offsets of the changes
	for i := len(edits) - 1; i >= 0; i-- {
		e := edits[i]
		newText = applyEdit(newText, e)
		if e.Offset < begin {
			begin = e.Offset
		}
		if e.Offset+e.Length > end {
			end = e.Offset + e.Length
		}
		end += len(e.Content) - e.Length
	}
	// create a single edit with all changes
	editLength := len(text) - (len(newText) - end) - begin
	return []Edit{{Offset: begin, Length: editLength, Content: sub(newText, begin, end)}}, nil
}

func applyEdit(text string, e Edit) string {
	return sub(text, 0, e.Offset) + e.Content + sub(text, e.Offset+e.Length, len(text))
}

// ApplyEdits is the port of jsonc-parser's applyEdits. It returns an
// "Overlapping edit" error when edits overlap.
func ApplyEdits(text string, edits []Edit) (string, error) {
	sorted := append([]Edit(nil), edits...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Offset == b.Offset {
			return a.Length < b.Length
		}
		return a.Offset < b.Offset
	})
	lastModifiedOffset := len(text)
	for i := len(sorted) - 1; i >= 0; i-- {
		e := sorted[i]
		if e.Offset+e.Length <= lastModifiedOffset {
			text = applyEdit(text, e)
		} else {
			return text, errors.New("Overlapping edit") //nolint:staticcheck // ST1005: message matches jsonc-parser byte for byte
		}
		lastModifiedOffset = e.Offset
	}
	return text, nil
}
