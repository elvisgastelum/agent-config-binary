package tuimacfix

import (
	"fmt"
	"io"
	"unicode/utf8"
)

// redacted is what a secret prints as, whatever the verb.
const redacted = "[redacted]"

// secret is the dedicated masked reader's buffer: the typed admin password lives here as bytes,
// never as a string field of the model. Every formatting verb prints a placeholder, so neither
// %v of the flow nor a panic value shows it, and wipe and take zero the bytes. Only the flow
// that owns it touches it, on the bubbletea goroutine, until take hands it to the run.
//
// The bytes sit one pointer further down (vault): fmt cannot call Format on a value in an
// unexported field and dumps it instead, and a dump prints a nested pointer as an address only.
type secret struct{ v *vault }

type vault struct{ b []byte }

func newSecret() *secret { return &secret{v: &vault{b: make([]byte, 0, 64)}} }

// String implements fmt.Stringer without the content.
func (s *secret) String() string { return redacted }

// GoString implements fmt.GoStringer without the content.
func (s *secret) GoString() string { return redacted }

// Format implements fmt.Formatter: every verb, %x and %q included, prints the placeholder.
func (s *secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, redacted) }

// add appends typed runes. When the buffer grows, the old backing array is wiped first, so no
// copy of a prefix is left behind.
func (s *secret) add(runes []rune) {
	if s.v == nil {
		s.v = &vault{}
	}
	for _, r := range runes {
		if s.v.b == nil {
			s.v.b = make([]byte, 0, 64)
		}
		if len(s.v.b)+utf8.UTFMax > cap(s.v.b) {
			grown := make([]byte, len(s.v.b), 2*cap(s.v.b)+utf8.UTFMax)
			copy(grown, s.v.b)
			clear(s.v.b[:cap(s.v.b)])
			s.v.b = grown
		}
		s.v.b = utf8.AppendRune(s.v.b, r)
	}
}

// backspace removes the last rune and wipes its bytes.
func (s *secret) backspace() {
	if s.v == nil || len(s.v.b) == 0 {
		return
	}
	_, size := utf8.DecodeLastRune(s.v.b)
	clear(s.v.b[len(s.v.b)-size:])
	s.v.b = s.v.b[:len(s.v.b)-size]
}

// count is the number of typed runes, what the mask shows.
func (s *secret) count() int {
	if s.v == nil {
		return 0
	}
	return utf8.RuneCount(s.v.b)
}

func (s *secret) empty() bool { return s.count() == 0 }

// wipe zeroes the buffer and drops it.
func (s *secret) wipe() {
	if s.v == nil {
		return
	}
	clear(s.v.b[:cap(s.v.b)])
	s.v.b = nil
}

// take returns the password and wipes the buffer: the returned string is the only copy left,
// and the caller drops it as soon as the fixer is done with it.
func (s *secret) take() string {
	if s.v == nil {
		return ""
	}
	pw := string(s.v.b)
	s.wipe()
	return pw
}
