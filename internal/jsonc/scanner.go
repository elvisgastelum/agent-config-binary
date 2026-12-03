// Package jsonc is a Go port of the scanner and parser of jsonc-parser 3.3.1.
//
// Offsets are byte offsets into the Go string. jsonc-parser uses UTF-16 code
// units; every offset is relative to the same text, so the two agree on which
// token sits where.
package jsonc

import (
	"unicode/utf8"
)

// syntaxKind mirrors jsonc-parser's SyntaxKind.
type syntaxKind int

const (
	kindOpenBraceToken     syntaxKind = 1
	kindCloseBraceToken    syntaxKind = 2
	kindOpenBracketToken   syntaxKind = 3
	kindCloseBracketToken  syntaxKind = 4
	kindCommaToken         syntaxKind = 5
	kindColonToken         syntaxKind = 6
	kindNullKeyword        syntaxKind = 7
	kindTrueKeyword        syntaxKind = 8
	kindFalseKeyword       syntaxKind = 9
	kindStringLiteral      syntaxKind = 10
	kindNumericLiteral     syntaxKind = 11
	kindLineCommentTrivia  syntaxKind = 12
	kindBlockCommentTrivia syntaxKind = 13
	kindLineBreakTrivia    syntaxKind = 14
	kindTrivia             syntaxKind = 15
	kindUnknown            syntaxKind = 16
	kindEOF                syntaxKind = 17
)

// scanError mirrors jsonc-parser's ScanError.
type scanError int

const (
	scanErrNone                   scanError = 0
	scanErrUnexpectedEndOfComment scanError = 1
	scanErrUnexpectedEndOfString  scanError = 2
	scanErrUnexpectedEndOfNumber  scanError = 3
	scanErrInvalidUnicode         scanError = 4
	scanErrInvalidEscapeCharacter scanError = 5
	scanErrInvalidCharacter       scanError = 6
)

// scanner is the port of createScanner(text, ignoreTrivia).
type scanner struct {
	text         string
	ignoreTrivia bool

	pos         int
	value       string
	tokenOffset int
	token       syntaxKind
	scanError   scanError
}

func newScanner(text string, ignoreTrivia bool) *scanner {
	return &scanner{text: text, ignoreTrivia: ignoreTrivia, token: kindUnknown}
}

// at is charCodeAt: it returns -1 (JS: NaN, which matches nothing) out of range.
// It works on bytes, which is exact for every ASCII character the scanner tests.
func (s *scanner) at(i int) int {
	if i < 0 || i >= len(s.text) {
		return -1
	}
	return int(s.text[i])
}

// substring is String.prototype.substring for in-range-or-clamped indexes.
func (s *scanner) substring(start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(s.text) {
		end = len(s.text)
	}
	if start > end {
		start, end = end, start
	}
	return s.text[start:end]
}

func (s *scanner) scanHexDigits(count int, exact bool) int {
	digits := 0
	value := 0
	for digits < count || !exact {
		ch := s.at(s.pos)
		switch {
		case ch >= '0' && ch <= '9':
			value = value*16 + ch - '0'
		case ch >= 'A' && ch <= 'F':
			value = value*16 + ch - 'A' + 10
		case ch >= 'a' && ch <= 'f':
			value = value*16 + ch - 'a' + 10
		default:
			goto done
		}
		s.pos++
		digits++
	}
done:
	if digits < count {
		value = -1
	}
	return value
}

func (s *scanner) scanNumber() string {
	start := s.pos
	if s.at(s.pos) == '0' {
		s.pos++
	} else {
		s.pos++
		for s.pos < len(s.text) && isDigit(s.at(s.pos)) {
			s.pos++
		}
	}
	if s.pos < len(s.text) && s.at(s.pos) == '.' {
		s.pos++
		if s.pos < len(s.text) && isDigit(s.at(s.pos)) {
			s.pos++
			for s.pos < len(s.text) && isDigit(s.at(s.pos)) {
				s.pos++
			}
		} else {
			s.scanError = scanErrUnexpectedEndOfNumber
			return s.substring(start, s.pos)
		}
	}
	end := s.pos
	if s.pos < len(s.text) && (s.at(s.pos) == 'E' || s.at(s.pos) == 'e') {
		s.pos++
		// Same operator precedence as the JS source: (pos < len && '+') || '-'.
		if (s.pos < len(s.text) && s.at(s.pos) == '+') || s.at(s.pos) == '-' {
			s.pos++
		}
		if s.pos < len(s.text) && isDigit(s.at(s.pos)) {
			s.pos++
			for s.pos < len(s.text) && isDigit(s.at(s.pos)) {
				s.pos++
			}
			end = s.pos
		} else {
			s.scanError = scanErrUnexpectedEndOfNumber
		}
	}
	return s.substring(start, end)
}

// appendEscapedRune appends r; surrogate halves cannot be represented in a Go
// string, so a lone surrogate is stored as its 3-byte WTF-8 form (ED A0..BF xx),
// which writeString prints back as a \uXXXX escape like JSON.stringify.
func appendEscapedRune(b []byte, r rune) []byte {
	if r >= 0xD800 && r <= 0xDFFF {
		return append(b, 0xE0|byte(r>>12), 0x80|byte(r>>6)&0x3F, 0x80|byte(r)&0x3F)
	}
	return utf8.AppendRune(b, r)
}

func (s *scanner) scanString() string {
	var result []byte
	start := s.pos
	for {
		if s.pos >= len(s.text) {
			result = append(result, s.substring(start, s.pos)...)
			s.scanError = scanErrUnexpectedEndOfString
			break
		}
		ch := s.at(s.pos)
		if ch == '"' {
			result = append(result, s.substring(start, s.pos)...)
			s.pos++
			break
		}
		if ch == '\\' {
			result = append(result, s.substring(start, s.pos)...)
			s.pos++
			if s.pos >= len(s.text) {
				s.scanError = scanErrUnexpectedEndOfString
				break
			}
			ch2 := s.at(s.pos)
			s.pos++
			switch ch2 {
			case '"':
				result = append(result, '"')
			case '\\':
				result = append(result, '\\')
			case '/':
				result = append(result, '/')
			case 'b':
				result = append(result, '\b')
			case 'f':
				result = append(result, '\f')
			case 'n':
				result = append(result, '\n')
			case 'r':
				result = append(result, '\r')
			case 't':
				result = append(result, '\t')
			case 'u':
				ch3 := s.scanHexDigits(4, true)
				if ch3 >= 0 {
					r := rune(ch3)
					// JS concatenates UTF-16 units, so a 😀 pair becomes
					// one character; combine pairs here. A lone surrogate becomes
					// utf8.RuneError.
					if r >= 0xD800 && r <= 0xDBFF && s.at(s.pos) == '\\' && s.at(s.pos+1) == 'u' {
						save := s.pos
						s.pos += 2
						lo := s.scanHexDigits(4, true)
						if lo >= 0xDC00 && lo <= 0xDFFF {
							r = 0x10000 + (r-0xD800)<<10 + rune(lo) - 0xDC00
						} else {
							s.pos = save
						}
					}
					result = appendEscapedRune(result, r)
				} else {
					s.scanError = scanErrInvalidUnicode
				}
			default:
				s.scanError = scanErrInvalidEscapeCharacter
				if ch2 >= 0x80 {
					// Skip the whole rune, not one byte of it.
					_, size := utf8.DecodeRuneInString(s.text[s.pos-1:])
					s.pos += size - 1
				}
			}
			start = s.pos
			continue
		}
		if ch >= 0 && ch <= 0x1f {
			if isLineBreak(ch) {
				result = append(result, s.substring(start, s.pos)...)
				s.scanError = scanErrUnexpectedEndOfString
				break
			} else {
				s.scanError = scanErrInvalidCharacter
				// mark as error but continue with string
			}
		}
		s.pos++
	}
	return string(result)
}

func (s *scanner) scan() syntaxKind {
	if s.ignoreTrivia {
		return s.scanNextNonTrivia()
	}
	return s.scanNext()
}

func (s *scanner) scanNext() syntaxKind {
	s.value = ""
	s.scanError = scanErrNone
	s.tokenOffset = s.pos

	if s.pos >= len(s.text) {
		// at the end
		s.tokenOffset = len(s.text)
		s.token = kindEOF
		return s.token
	}

	code := s.at(s.pos)

	// trivia: whitespace
	if isWhiteSpace(code) {
		for {
			s.pos++
			s.value += string(rune(code))
			code = s.at(s.pos)
			if !isWhiteSpace(code) {
				break
			}
		}
		s.token = kindTrivia
		return s.token
	}

	// trivia: newlines
	if isLineBreak(code) {
		s.pos++
		s.value += string(rune(code))
		if code == '\r' && s.at(s.pos) == '\n' {
			s.pos++
			s.value += "\n"
		}
		s.token = kindLineBreakTrivia
		return s.token
	}

	switch code {
	// tokens: []{}:,
	case '{':
		s.pos++
		s.token = kindOpenBraceToken
		return s.token
	case '}':
		s.pos++
		s.token = kindCloseBraceToken
		return s.token
	case '[':
		s.pos++
		s.token = kindOpenBracketToken
		return s.token
	case ']':
		s.pos++
		s.token = kindCloseBracketToken
		return s.token
	case ':':
		s.pos++
		s.token = kindColonToken
		return s.token
	case ',':
		s.pos++
		s.token = kindCommaToken
		return s.token

	// strings
	case '"':
		s.pos++
		s.value = s.scanString()
		s.token = kindStringLiteral
		return s.token

	// comments
	case '/':
		// Quirk kept from the JS source: start is one before the slash.
		start := s.pos - 1
		// Single-line comment
		if s.at(s.pos+1) == '/' {
			s.pos += 2
			for s.pos < len(s.text) {
				if isLineBreak(s.at(s.pos)) {
					break
				}
				s.pos++
			}
			s.value = s.substring(start, s.pos)
			s.token = kindLineCommentTrivia
			return s.token
		}
		// Multi-line comment
		if s.at(s.pos+1) == '*' {
			s.pos += 2
			safeLength := len(s.text) - 1 // For lookahead.
			commentClosed := false
			for s.pos < safeLength {
				ch := s.at(s.pos)
				if ch == '*' && s.at(s.pos+1) == '/' {
					s.pos += 2
					commentClosed = true
					break
				}
				s.pos++
				if isLineBreak(ch) {
					if ch == '\r' && s.at(s.pos) == '\n' {
						s.pos++
					}
				}
			}
			if !commentClosed {
				s.pos++
				s.scanError = scanErrUnexpectedEndOfComment
			}
			s.value = s.substring(start, s.pos)
			s.token = kindBlockCommentTrivia
			return s.token
		}
		// just a single slash
		s.value += string(rune(code))
		s.pos++
		s.token = kindUnknown
		return s.token

	// numbers
	case '-':
		s.value += string(rune(code))
		s.pos++
		if s.pos == len(s.text) || !isDigit(s.at(s.pos)) {
			s.token = kindUnknown
			return s.token
		}
		// found a minus, followed by a number so proceed with scanning numbers
		s.value += s.scanNumber()
		s.token = kindNumericLiteral
		return s.token
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		s.value += s.scanNumber()
		s.token = kindNumericLiteral
		return s.token

	// literals and unknown symbols
	default:
		// is a literal? Read the full word. Non-ASCII bytes are all "unknown
		// content", so byte stepping stops on rune boundaries.
		for s.pos < len(s.text) && isUnknownContentCharacter(code) {
			s.pos++
			code = s.at(s.pos)
		}
		if s.tokenOffset != s.pos {
			s.value = s.text[s.tokenOffset:s.pos]
			// keywords: true, false, null
			switch s.value {
			case "true":
				s.token = kindTrueKeyword
				return s.token
			case "false":
				s.token = kindFalseKeyword
				return s.token
			case "null":
				s.token = kindNullKeyword
				return s.token
			}
			s.token = kindUnknown
			return s.token
		}
		// some unknown single character: advance by the whole rune
		_, size := utf8.DecodeRuneInString(s.text[s.pos:])
		s.value += s.text[s.pos : s.pos+size]
		s.pos += size
		s.token = kindUnknown
		return s.token
	}
}

func isUnknownContentCharacter(code int) bool {
	if isWhiteSpace(code) || isLineBreak(code) {
		return false
	}
	switch code {
	case '}', ']', '{', '[', '"', ':', ',', '/':
		return false
	}
	return true
}

func (s *scanner) scanNextNonTrivia() syntaxKind {
	for {
		result := s.scanNext()
		if result < kindLineCommentTrivia || result > kindTrivia {
			return result
		}
	}
}

func (s *scanner) getToken() syntaxKind     { return s.token }
func (s *scanner) getTokenValue() string    { return s.value }
func (s *scanner) getTokenOffset() int      { return s.tokenOffset }
func (s *scanner) getTokenLength() int      { return s.pos - s.tokenOffset }
func (s *scanner) getTokenError() scanError { return s.scanError }

// isWhiteSpace matches jsonc-parser 3.3.1: only space and tab (not the wider
// Unicode set).
func isWhiteSpace(ch int) bool { return ch == ' ' || ch == '\t' }

func isLineBreak(ch int) bool { return ch == '\n' || ch == '\r' }

func isDigit(ch int) bool { return ch >= '0' && ch <= '9' }
