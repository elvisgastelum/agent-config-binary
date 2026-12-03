package jsonc

import "strings"

// Range is a text range in bytes.
type Range struct{ Offset, Length int }

// Edit is a text edit: replace Length bytes at Offset with Content.
type Edit struct {
	Offset, Length int
	Content        string
}

// FormattingOptions mirrors jsonc-parser's FormattingOptions.
type FormattingOptions struct {
	TabSize            int
	InsertSpaces       bool
	EOL                string
	InsertFinalNewline bool
	KeepLines          bool
}

// Size of jsonc-parser's cachedBreakLinesWithSpaces arrays.
const maxCachedValues = 200

// undefinedContent stands for the JS value undefined in replace content.
const undefinedContent = "\x00undefined"

func repeat(s string, count int) string {
	if count <= 0 {
		return ""
	}
	return strings.Repeat(s, count)
}

// sub is JS String.prototype.substring for byte offsets.
func sub(s string, start, end int) string {
	clamp := func(i int) int {
		if i < 0 {
			return 0
		}
		if i > len(s) {
			return len(s)
		}
		return i
	}
	start, end = clamp(start), clamp(end)
	if start > end {
		start, end = end, start
	}
	return s[start:end]
}

// Format is the port of jsonc-parser's format(). A nil rng formats the whole text.
func Format(documentText string, rng *Range, options FormattingOptions) []Edit {
	edits, _ := format(documentText, rng, options)
	return edits
}

// format also reports whether an added edit had JS undefined content, which
// makes jsonc-parser's withFormatting throw.
func format(documentText string, rng *Range, options FormattingOptions) ([]Edit, bool) {
	var initialIndentLevel, formatTextStart, rangeStart, rangeEnd int
	var formatText string
	if rng != nil {
		rangeStart = rng.Offset
		rangeEnd = rangeStart + rng.Length
		formatTextStart = rangeStart
		for formatTextStart > 0 && !isEOL(documentText, formatTextStart-1) {
			formatTextStart--
		}
		endOffset := rangeEnd
		for endOffset < len(documentText) && !isEOL(documentText, endOffset) {
			endOffset++
		}
		formatText = sub(documentText, formatTextStart, endOffset)
		initialIndentLevel = computeIndentLevel(formatText, options)
	} else {
		formatText = documentText
		initialIndentLevel = 0
		formatTextStart = 0
		rangeStart = 0
		rangeEnd = len(documentText)
	}
	eol := getEOL(options, documentText)
	eolFastPathSupported := eol == "\n" || eol == "\r" || eol == "\r\n"

	numberLineBreaks := 0
	indentLevel := 0
	var indentValue string
	if options.InsertSpaces {
		tabSize := options.TabSize
		if tabSize == 0 {
			tabSize = 4
		}
		indentValue = repeat(" ", tabSize)
	} else {
		indentValue = "\t"
	}

	sc := newScanner(formatText, false)
	hasError := false

	newLinesAndIndent := func() string {
		if numberLineBreaks > 1 {
			return repeat(eol, numberLineBreaks) + repeat(indentValue, initialIndentLevel+indentLevel)
		}
		amountOfSpaces := len(indentValue) * (initialIndentLevel + indentLevel)
		if !eolFastPathSupported || amountOfSpaces > maxCachedValues {
			return eol + repeat(indentValue, initialIndentLevel+indentLevel)
		}
		if amountOfSpaces <= 0 {
			return eol
		}
		if amountOfSpaces == maxCachedValues {
			// the JS cache array has no entry at its own length
			return undefinedContent
		}
		return eol + repeat(indentValue, initialIndentLevel+indentLevel)
	}

	scanNext := func() syntaxKind {
		token := sc.scan()
		numberLineBreaks = 0
		for token == kindTrivia || token == kindLineBreakTrivia {
			if token == kindLineBreakTrivia && options.KeepLines {
				numberLineBreaks++
			} else if token == kindLineBreakTrivia {
				numberLineBreaks = 1
			}
			token = sc.scan()
		}
		hasError = token == kindUnknown || sc.getTokenError() != scanErrNone
		return token
	}

	editOperations := []Edit{}
	sawUndefined := false
	addEdit := func(text string, startOffset, endOffset int) {
		undef := text == undefinedContent
		if undef {
			text = "undefined"
		}
		if !hasError && (rng == nil || (startOffset < rangeEnd && endOffset > rangeStart)) &&
			(undef || sub(documentText, startOffset, endOffset) != text) {
			editOperations = append(editOperations, Edit{Offset: startOffset, Length: endOffset - startOffset, Content: text})
			sawUndefined = sawUndefined || undef
		}
	}

	firstToken := scanNext()
	if options.KeepLines && numberLineBreaks > 0 {
		addEdit(repeat(eol, numberLineBreaks), 0, 0)
	}
	if firstToken != kindEOF {
		firstTokenStart := sc.getTokenOffset() + formatTextStart
		addEdit(repeat(indentValue, initialIndentLevel), formatTextStart, firstTokenStart)
	}

	for firstToken != kindEOF {
		firstTokenEnd := sc.getTokenOffset() + sc.getTokenLength() + formatTextStart
		secondToken := scanNext()

		replaceContent := ""
		needsLineBreak := false
		for numberLineBreaks == 0 && (secondToken == kindLineCommentTrivia || secondToken == kindBlockCommentTrivia) {
			commentTokenStart := sc.getTokenOffset() + formatTextStart
			addEdit(" ", firstTokenEnd, commentTokenStart)
			firstTokenEnd = sc.getTokenOffset() + sc.getTokenLength() + formatTextStart
			needsLineBreak = secondToken == kindLineCommentTrivia
			if needsLineBreak {
				replaceContent = newLinesAndIndent()
			} else {
				replaceContent = ""
			}
			secondToken = scanNext()
		}

		switch secondToken {
		case kindCloseBraceToken:
			if firstToken != kindOpenBraceToken {
				indentLevel--
			}
			if options.KeepLines && numberLineBreaks > 0 || !options.KeepLines && firstToken != kindOpenBraceToken {
				replaceContent = newLinesAndIndent()
			} else if options.KeepLines {
				replaceContent = " "
			}
		case kindCloseBracketToken:
			if firstToken != kindOpenBracketToken {
				indentLevel--
			}
			if options.KeepLines && numberLineBreaks > 0 || !options.KeepLines && firstToken != kindOpenBracketToken {
				replaceContent = newLinesAndIndent()
			} else if options.KeepLines {
				replaceContent = " "
			}
		default:
			switch firstToken {
			case kindOpenBracketToken, kindOpenBraceToken:
				indentLevel++
				if options.KeepLines && numberLineBreaks > 0 || !options.KeepLines {
					replaceContent = newLinesAndIndent()
				} else {
					replaceContent = " "
				}
			case kindCommaToken:
				if options.KeepLines && numberLineBreaks > 0 || !options.KeepLines {
					replaceContent = newLinesAndIndent()
				} else {
					replaceContent = " "
				}
			case kindLineCommentTrivia:
				replaceContent = newLinesAndIndent()
			case kindBlockCommentTrivia:
				if numberLineBreaks > 0 {
					replaceContent = newLinesAndIndent()
				} else if !needsLineBreak {
					replaceContent = " "
				}
			case kindColonToken:
				if options.KeepLines && numberLineBreaks > 0 {
					replaceContent = newLinesAndIndent()
				} else if !needsLineBreak {
					replaceContent = " "
				}
			case kindStringLiteral:
				if options.KeepLines && numberLineBreaks > 0 {
					replaceContent = newLinesAndIndent()
				} else if secondToken == kindColonToken && !needsLineBreak {
					replaceContent = ""
				}
			case kindNullKeyword, kindTrueKeyword, kindFalseKeyword, kindNumericLiteral,
				kindCloseBraceToken, kindCloseBracketToken:
				if options.KeepLines && numberLineBreaks > 0 {
					replaceContent = newLinesAndIndent()
				} else {
					if (secondToken == kindLineCommentTrivia || secondToken == kindBlockCommentTrivia) && !needsLineBreak {
						replaceContent = " "
					} else if secondToken != kindCommaToken && secondToken != kindEOF {
						hasError = true
					}
				}
			case kindUnknown:
				hasError = true
			}
			if numberLineBreaks > 0 && (secondToken == kindLineCommentTrivia || secondToken == kindBlockCommentTrivia) {
				replaceContent = newLinesAndIndent()
			}
		}

		if secondToken == kindEOF {
			if options.KeepLines && numberLineBreaks > 0 {
				replaceContent = newLinesAndIndent()
			} else if options.InsertFinalNewline {
				replaceContent = eol
			} else {
				replaceContent = ""
			}
		}

		secondTokenStart := sc.getTokenOffset() + formatTextStart
		addEdit(replaceContent, firstTokenEnd, secondTokenStart)
		firstToken = secondToken
	}
	return editOperations, sawUndefined
}

func computeIndentLevel(content string, options FormattingOptions) int {
	nChars := 0
	tabSize := options.TabSize
	if tabSize == 0 {
		tabSize = 4
	}
scan:
	for i := 0; i < len(content); i++ {
		ch := content[i]
		switch ch {
		case ' ':
			nChars++
		case '\t':
			nChars += tabSize
		default:
			break scan
		}
	}
	return nChars / tabSize
}

func getEOL(options FormattingOptions, text string) string {
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch ch {
		case '\r':
			if i+1 < len(text) && text[i+1] == '\n' {
				return "\r\n"
			}
			return "\r"
		case '\n':
			return "\n"
		}
	}
	if options.EOL != "" {
		return options.EOL
	}
	return "\n"
}

// isEOL reports whether the byte at offset is a line break. Like the JS
// original (charAt out of range yields ""), an out-of-range offset counts as EOL.
func isEOL(text string, offset int) bool {
	if offset < 0 || offset >= len(text) {
		return true
	}
	return text[offset] == '\r' || text[offset] == '\n'
}
