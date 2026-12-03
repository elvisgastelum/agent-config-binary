package jsonc

import "strconv"

// ParseErrorCode mirrors jsonc-parser's ParseErrorCode.
type ParseErrorCode int

const (
	InvalidSymbol          ParseErrorCode = 1
	InvalidNumberFormat    ParseErrorCode = 2
	PropertyNameExpected   ParseErrorCode = 3
	ValueExpected          ParseErrorCode = 4
	ColonExpected          ParseErrorCode = 5
	CommaExpected          ParseErrorCode = 6
	CloseBraceExpected     ParseErrorCode = 7
	CloseBracketExpected   ParseErrorCode = 8
	EndOfFileExpected      ParseErrorCode = 9
	InvalidCommentToken    ParseErrorCode = 10
	UnexpectedEndOfComment ParseErrorCode = 11
	UnexpectedEndOfString  ParseErrorCode = 12
	UnexpectedEndOfNumber  ParseErrorCode = 13
	InvalidUnicode         ParseErrorCode = 14
	InvalidEscapeCharacter ParseErrorCode = 15
	InvalidCharacter       ParseErrorCode = 16
)

// ParseError is one error reported while parsing.
type ParseError struct {
	Error  ParseErrorCode
	Offset int
	Length int
}

// ParseOptions mirrors jsonc-parser's ParseOptions.
type ParseOptions struct {
	DisallowComments   bool
	AllowTrailingComma bool
	AllowEmptyContent  bool
}

// NodeType is the type of a tree Node.
type NodeType string

const (
	NodeObject   NodeType = "object"
	NodeArray    NodeType = "array"
	NodeProperty NodeType = "property"
	NodeString   NodeType = "string"
	NodeNumber   NodeType = "number"
	NodeBoolean  NodeType = "boolean"
	NodeNull     NodeType = "null"
)

// Node is a node of the tree built by ParseTree.
type Node struct {
	Type        NodeType
	Offset      int
	Length      int
	ColonOffset int // -1 when absent
	Parent      *Node
	Children    []*Node
	Value       *Value // string/number/boolean/null literals and property keys
}

func resolveOptions(opts *ParseOptions) ParseOptions {
	if opts == nil {
		return ParseOptions{} // ParseOptions.DEFAULT
	}
	return *opts
}

// visitor mirrors the subset of JSONVisitor used by parse and parseTree. Nil
// callbacks are skipped.
type visitor struct {
	onObjectBegin    func(offset, length int)
	onObjectProperty func(name string, offset, length int)
	onObjectEnd      func(offset, length int)
	onArrayBegin     func(offset, length int)
	onArrayEnd       func(offset, length int)
	onLiteralValue   func(value *Value, offset, length int)
	onSeparator      func(sep byte, offset, length int)
	onError          func(code ParseErrorCode, offset, length int)
}

// visit is the port of jsonc-parser's visit. Callbacks never return false here,
// so the suppressedCallbacks bookkeeping is not needed.
func visit(text string, v *visitor, options ParseOptions) bool {
	sc := newScanner(text, false)
	disallowComments := options.DisallowComments
	allowTrailingComma := options.AllowTrailingComma

	off := func() (int, int) { return sc.getTokenOffset(), sc.getTokenLength() }
	onObjectBegin := func() {
		if v.onObjectBegin != nil {
			o, l := off()
			v.onObjectBegin(o, l)
		}
	}
	onObjectEnd := func() {
		if v.onObjectEnd != nil {
			o, l := off()
			v.onObjectEnd(o, l)
		}
	}
	onArrayBegin := func() {
		if v.onArrayBegin != nil {
			o, l := off()
			v.onArrayBegin(o, l)
		}
	}
	onArrayEnd := func() {
		if v.onArrayEnd != nil {
			o, l := off()
			v.onArrayEnd(o, l)
		}
	}
	onObjectProperty := func(name string) {
		if v.onObjectProperty != nil {
			o, l := off()
			v.onObjectProperty(name, o, l)
		}
	}
	onLiteralValue := func(val *Value) {
		if v.onLiteralValue != nil {
			o, l := off()
			v.onLiteralValue(val, o, l)
		}
	}
	onSeparator := func(sep byte) {
		if v.onSeparator != nil {
			o, l := off()
			v.onSeparator(sep, o, l)
		}
	}
	onError := func(code ParseErrorCode) {
		if v.onError != nil {
			o, l := off()
			v.onError(code, o, l)
		}
	}

	var handleError func(code ParseErrorCode, skipUntilAfter, skipUntil []syntaxKind)
	contains := func(kinds []syntaxKind, k syntaxKind) bool {
		for _, x := range kinds {
			if x == k {
				return true
			}
		}
		return false
	}

	scanNext := func() syntaxKind {
		for {
			token := sc.scan()
			switch sc.getTokenError() {
			case scanErrInvalidUnicode:
				handleError(InvalidUnicode, nil, nil)
			case scanErrInvalidEscapeCharacter:
				handleError(InvalidEscapeCharacter, nil, nil)
			case scanErrUnexpectedEndOfNumber:
				handleError(UnexpectedEndOfNumber, nil, nil)
			case scanErrUnexpectedEndOfComment:
				if !disallowComments {
					handleError(UnexpectedEndOfComment, nil, nil)
				}
			case scanErrUnexpectedEndOfString:
				handleError(UnexpectedEndOfString, nil, nil)
			case scanErrInvalidCharacter:
				handleError(InvalidCharacter, nil, nil)
			}
			switch token {
			case kindLineCommentTrivia, kindBlockCommentTrivia:
				if disallowComments {
					handleError(InvalidCommentToken, nil, nil)
				}
				// else onComment(): no visitor here uses comments
			case kindUnknown:
				handleError(InvalidSymbol, nil, nil)
			case kindTrivia, kindLineBreakTrivia:
			default:
				return token
			}
		}
	}

	handleError = func(code ParseErrorCode, skipUntilAfter, skipUntil []syntaxKind) {
		onError(code)
		if len(skipUntilAfter)+len(skipUntil) > 0 {
			token := sc.getToken()
			for token != kindEOF {
				if contains(skipUntilAfter, token) {
					scanNext()
					break
				} else if contains(skipUntil, token) {
					break
				}
				token = scanNext()
			}
		}
	}

	var parseValue func() bool

	parseString := func(isValue bool) bool {
		value := sc.getTokenValue()
		if isValue {
			onLiteralValue(NewString(value))
		} else {
			onObjectProperty(value)
		}
		scanNext()
		return true
	}

	parseLiteral := func() bool {
		switch sc.getToken() {
		case kindNumericLiteral:
			tokenValue := sc.getTokenValue()
			lit := tokenValue
			// Number(tokenValue) is NaN exactly when ParseFloat reports a syntax
			// error; out-of-range values are Infinity in JS, not NaN.
			if _, err := strconv.ParseFloat(tokenValue, 64); err != nil {
				if ne, ok := err.(*strconv.NumError); ok && ne.Err == strconv.ErrSyntax {
					handleError(InvalidNumberFormat, nil, nil)
					lit = "0"
				}
			}
			onLiteralValue(NewNumber(lit))
		case kindNullKeyword:
			onLiteralValue(NewNull())
		case kindTrueKeyword:
			onLiteralValue(NewBool(true))
		case kindFalseKeyword:
			onLiteralValue(NewBool(false))
		default:
			return false
		}
		scanNext()
		return true
	}

	parseProperty := func() bool {
		if sc.getToken() != kindStringLiteral {
			handleError(PropertyNameExpected, nil, []syntaxKind{kindCloseBraceToken, kindCommaToken})
			return false
		}
		parseString(false)
		if sc.getToken() == kindColonToken {
			onSeparator(':')
			scanNext() // consume colon
			if !parseValue() {
				handleError(ValueExpected, nil, []syntaxKind{kindCloseBraceToken, kindCommaToken})
			}
		} else {
			handleError(ColonExpected, nil, []syntaxKind{kindCloseBraceToken, kindCommaToken})
		}
		return true
	}

	parseObject := func() bool {
		onObjectBegin()
		scanNext() // consume open brace
		needsComma := false
		for sc.getToken() != kindCloseBraceToken && sc.getToken() != kindEOF {
			if sc.getToken() == kindCommaToken {
				if !needsComma {
					handleError(ValueExpected, nil, nil)
				}
				onSeparator(',')
				scanNext() // consume comma
				if sc.getToken() == kindCloseBraceToken && allowTrailingComma {
					break
				}
			} else if needsComma {
				handleError(CommaExpected, nil, nil)
			}
			if !parseProperty() {
				handleError(ValueExpected, nil, []syntaxKind{kindCloseBraceToken, kindCommaToken})
			}
			needsComma = true
		}
		onObjectEnd()
		if sc.getToken() != kindCloseBraceToken {
			handleError(CloseBraceExpected, []syntaxKind{kindCloseBraceToken}, nil)
		} else {
			scanNext() // consume close brace
		}
		return true
	}

	parseArray := func() bool {
		onArrayBegin()
		scanNext() // consume open bracket
		needsComma := false
		for sc.getToken() != kindCloseBracketToken && sc.getToken() != kindEOF {
			if sc.getToken() == kindCommaToken {
				if !needsComma {
					handleError(ValueExpected, nil, nil)
				}
				onSeparator(',')
				scanNext() // consume comma
				if sc.getToken() == kindCloseBracketToken && allowTrailingComma {
					break
				}
			} else if needsComma {
				handleError(CommaExpected, nil, nil)
			}
			if !parseValue() {
				handleError(ValueExpected, nil, []syntaxKind{kindCloseBracketToken, kindCommaToken})
			}
			needsComma = true
		}
		onArrayEnd()
		if sc.getToken() != kindCloseBracketToken {
			handleError(CloseBracketExpected, []syntaxKind{kindCloseBracketToken}, nil)
		} else {
			scanNext() // consume close bracket
		}
		return true
	}

	parseValue = func() bool {
		switch sc.getToken() {
		case kindOpenBracketToken:
			return parseArray()
		case kindOpenBraceToken:
			return parseObject()
		case kindStringLiteral:
			return parseString(true)
		default:
			return parseLiteral()
		}
	}

	scanNext()
	if sc.getToken() == kindEOF {
		if options.AllowEmptyContent {
			return true
		}
		handleError(ValueExpected, nil, nil)
		return false
	}
	if !parseValue() {
		handleError(ValueExpected, nil, nil)
		return false
	}
	if sc.getToken() != kindEOF {
		handleError(EndOfFileExpected, nil, nil)
	}
	return true
}

// Parse is the port of jsonc-parser's parse(): it returns the ordered value
// tree, or nil when the result is undefined (empty or invalid first value).
// Duplicate keys keep their first position and take the last value (JS
// assignment semantics). Deviation: JS orders integer-like keys first; this
// port keeps pure insertion order.
func Parse(text string, opts *ParseOptions) (*Value, []ParseError) {
	var errs []ParseError
	var currentProperty string
	hasProperty := false
	root := NewArray()
	currentParent := root
	var previousParents []*Value

	onValue := func(value *Value) {
		if currentParent.Kind == Array {
			currentParent.Items = append(currentParent.Items, value)
		} else if hasProperty {
			currentParent.set(currentProperty, value)
		}
	}
	vis := &visitor{
		onObjectBegin: func(int, int) {
			object := NewObject()
			onValue(object)
			previousParents = append(previousParents, currentParent)
			currentParent = object
			hasProperty = false
		},
		onObjectProperty: func(name string, _, _ int) {
			currentProperty = name
			hasProperty = true
		},
		onObjectEnd: func(int, int) {
			currentParent = previousParents[len(previousParents)-1]
			previousParents = previousParents[:len(previousParents)-1]
		},
		onArrayBegin: func(int, int) {
			array := NewArray()
			onValue(array)
			previousParents = append(previousParents, currentParent)
			currentParent = array
			hasProperty = false
		},
		onArrayEnd: func(int, int) {
			currentParent = previousParents[len(previousParents)-1]
			previousParents = previousParents[:len(previousParents)-1]
		},
		onLiteralValue: func(value *Value, _, _ int) { onValue(value) },
		onError: func(code ParseErrorCode, offset, length int) {
			errs = append(errs, ParseError{Error: code, Offset: offset, Length: length})
		},
	}
	visit(text, vis, resolveOptions(opts))
	if len(root.Items) == 0 {
		return nil, errs
	}
	return root.Items[0], errs
}

func nodeTypeOf(v *Value) NodeType {
	switch v.Kind {
	case Bool:
		return NodeBoolean
	case Number:
		return NodeNumber
	case String:
		return NodeString
	case Array:
		return NodeArray
	case Object:
		return NodeObject
	}
	return NodeNull
}

// ParseTree is the port of jsonc-parser's parseTree(). It returns a nil root
// when jsonc-parser returns undefined.
func ParseTree(text string, opts *ParseOptions) (*Node, []ParseError) {
	var errs []ParseError
	currentParent := &Node{Type: NodeArray, Offset: -1, Length: -1, ColonOffset: -1} // artificial root

	ensurePropertyComplete := func(endOffset int) {
		if currentParent.Type == NodeProperty {
			currentParent.Length = endOffset - currentParent.Offset
			currentParent = currentParent.Parent
		}
	}
	onValue := func(n *Node) *Node {
		currentParent.Children = append(currentParent.Children, n)
		return n
	}
	vis := &visitor{
		onObjectBegin: func(offset, _ int) {
			currentParent = onValue(&Node{Type: NodeObject, Offset: offset, Length: -1, ColonOffset: -1, Parent: currentParent})
		},
		onObjectProperty: func(name string, offset, length int) {
			currentParent = onValue(&Node{Type: NodeProperty, Offset: offset, Length: -1, ColonOffset: -1, Parent: currentParent})
			currentParent.Children = append(currentParent.Children, &Node{
				Type: NodeString, Value: NewString(name), Offset: offset, Length: length, ColonOffset: -1, Parent: currentParent,
			})
		},
		onObjectEnd: func(offset, length int) {
			ensurePropertyComplete(offset + length) // in case of a missing value for a property: make sure property is complete
			currentParent.Length = offset + length - currentParent.Offset
			currentParent = currentParent.Parent
			ensurePropertyComplete(offset + length)
		},
		onArrayBegin: func(offset, _ int) {
			currentParent = onValue(&Node{Type: NodeArray, Offset: offset, Length: -1, ColonOffset: -1, Parent: currentParent})
		},
		onArrayEnd: func(offset, length int) {
			currentParent.Length = offset + length - currentParent.Offset
			currentParent = currentParent.Parent
			ensurePropertyComplete(offset + length)
		},
		onLiteralValue: func(value *Value, offset, length int) {
			onValue(&Node{Type: nodeTypeOf(value), Offset: offset, Length: length, ColonOffset: -1, Parent: currentParent, Value: value})
			ensurePropertyComplete(offset + length)
		},
		onSeparator: func(sep byte, offset, _ int) {
			if currentParent.Type == NodeProperty {
				switch sep {
				case ':':
					currentParent.ColonOffset = offset
				case ',':
					ensurePropertyComplete(offset)
				}
			}
		},
		onError: func(code ParseErrorCode, offset, length int) {
			errs = append(errs, ParseError{Error: code, Offset: offset, Length: length})
		},
	}
	visit(text, vis, resolveOptions(opts))
	if len(currentParent.Children) == 0 {
		return nil, errs
	}
	result := currentParent.Children[0]
	result.Parent = nil
	return result, errs
}

// FindNodeAtLocation finds the node at path, whose segments are string
// (property name) or int (array index).
func FindNodeAtLocation(root *Node, path []any) *Node {
	if root == nil {
		return nil
	}
	node := root
	for _, segment := range path {
		switch seg := segment.(type) {
		case string:
			if node.Type != NodeObject {
				return nil
			}
			found := false
			for _, propertyNode := range node.Children {
				if len(propertyNode.Children) == 2 && propertyNode.Children[0].Value != nil &&
					propertyNode.Children[0].Value.Str == seg {
					node = propertyNode.Children[1]
					found = true
					break
				}
			}
			if !found {
				return nil
			}
		case int:
			if node.Type != NodeArray || seg < 0 || seg >= len(node.Children) {
				return nil
			}
			node = node.Children[seg]
		default:
			return nil
		}
	}
	return node
}

// GetNodeValue is the port of getNodeValue: it evaluates the value of a node.
// Property nodes (and nil) evaluate to nil.
func GetNodeValue(n *Node) *Value {
	if n == nil {
		return nil
	}
	switch n.Type {
	case NodeArray:
		arr := NewArray()
		for _, c := range n.Children {
			arr.Items = append(arr.Items, GetNodeValue(c))
		}
		return arr
	case NodeObject:
		obj := NewObject()
		for _, prop := range n.Children {
			if len(prop.Children) > 1 {
				obj.set(prop.Children[0].Value.Str, GetNodeValue(prop.Children[1]))
			}
		}
		return obj
	case NodeNull, NodeString, NodeNumber, NodeBoolean:
		return n.Value
	}
	return nil
}
