package tuimacfix

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
)

const testPassword = "Pa55-w0rd!zq"

func typed(s string) *secret {
	p := newSecret()
	p.add([]rune(s))
	return p
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func TestSecretAddBackspaceMultibyte(t *testing.T) {
	s := typed("aé€😀")
	if s.count() != 4 || s.empty() {
		t.Fatalf("count = %d", s.count())
	}
	s.backspace()
	if s.count() != 3 || string(s.v.b) != "aé€" {
		t.Fatalf("after one backspace: %d %q", s.count(), s.v.b)
	}
	s.backspace()
	s.backspace()
	if s.count() != 1 || string(s.v.b) != "a" {
		t.Fatalf("after three: %d %q", s.count(), s.v.b)
	}
	s.backspace()
	s.backspace() // past empty: no-op
	if !s.empty() || s.count() != 0 {
		t.Fatalf("not empty: %q", s.v.b)
	}
}

func TestSecretBackspaceWipesRemovedBytes(t *testing.T) {
	s := typed("a€")
	full := s.v.b[:cap(s.v.b)]
	s.backspace()
	if !allZero(full[1:]) {
		t.Errorf("removed bytes not wiped: %v", full[:6])
	}
}

func TestSecretTakeReturnsAndClears(t *testing.T) {
	s := typed(testPassword)
	full := s.v.b[:cap(s.v.b)]
	if got := s.take(); got != testPassword {
		t.Errorf("take = %q", got)
	}
	if s.v.b != nil || !s.empty() || s.count() != 0 {
		t.Errorf("buffer left: %v", s.v.b)
	}
	if !allZero(full) {
		t.Errorf("backing array not wiped")
	}
}

func TestSecretWipeZeroesBackingArray(t *testing.T) {
	s := typed(testPassword)
	full := s.v.b[:cap(s.v.b)]
	s.wipe()
	if s.v.b != nil {
		t.Errorf("buffer not dropped")
	}
	if !allZero(full) {
		t.Errorf("backing array not wiped: %v", full)
	}
	s.wipe() // wiping twice is safe
}

func TestSecretGrowthWipesOldBackingArray(t *testing.T) {
	s := typed(strings.Repeat("x", 50))
	old := s.v.b[:cap(s.v.b)]
	if len(old) != 64 {
		t.Fatalf("cap = %d", len(old))
	}
	s.add([]rune(strings.Repeat("y", 30)))
	if cap(s.v.b) <= 64 {
		t.Fatalf("buffer did not grow: %d", cap(s.v.b))
	}
	if !allZero(old) {
		t.Errorf("old backing array not wiped after growth")
	}
	if string(s.v.b) != strings.Repeat("x", 50)+strings.Repeat("y", 30) {
		t.Errorf("content lost on growth: %q", s.v.b)
	}
}

func TestSecretNeverFormatsThePassword(t *testing.T) {
	s := typed(testPassword)
	type holder struct{ S *secret }
	// The flow keeps its secret in an unexported field, where fmt cannot call Format and dumps
	// the struct instead: the bytes sit behind one more pointer, which a dump prints as an
	// address, so every verb is safe there too.
	type hidden struct{ s *secret }
	h := holder{S: s}
	targets := map[string]any{"secret": s, "struct": h, "struct pointer": &h,
		"unexported": hidden{s}, "unexported pointer": &hidden{s}}
	for name, v := range targets {
		verbs := []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"}
		for _, verb := range verbs {
			out := fmt.Sprintf(verb, v)
			if strings.Contains(out, testPassword) {
				t.Errorf("%s %s leaked: %s", name, verb, out)
			}
			// the hex and decimal encodings of the bytes must not show either
			if strings.Contains(out, fmt.Sprintf("%x", testPassword)) || strings.Contains(out, fmt.Sprint([]byte(testPassword))) {
				t.Errorf("%s %s leaked encoded: %s", name, verb, out)
			}
		}
	}
	if got := fmt.Sprintf("%s", s); got != redacted {
		t.Errorf("%%s = %q", got)
	}
}

func TestSecretPanicValueHasNoPassword(t *testing.T) {
	s := typed(testPassword)
	var got string
	func() {
		defer func() { got = fmt.Sprint(recover()) }()
		panic(s)
	}()
	if got == "" || strings.Contains(got, testPassword) {
		t.Errorf("panic value = %q", got)
	}
}

// TestFlowNeverFormatsTheTypedPassword drives the flow to the password step directly and
// prints the whole model, and its view, with every verb while the password sits in it.
func TestFlowNeverFormatsTheTypedPassword(t *testing.T) {
	f := New(&tuiapp.Env{}, Deps{Supported: true}, false)
	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyEnter},                      // This Mac
		{Type: tea.KeyDown}, {Type: tea.KeyEnter}, // Fix
		{Type: tea.KeyEnter}, // Type it now
		{Type: tea.KeyRunes, Runes: []rune(testPassword)},
	} {
		f, _ = f.Update(k)
	}
	if got := f.View(); strings.Contains(got, testPassword) || !strings.Contains(got, strings.Repeat("•", len([]rune(testPassword)))) {
		t.Fatalf("view = %q", got)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%X", "%d"} {
		out := fmt.Sprintf(verb, f)
		if strings.Contains(out, testPassword) || strings.Contains(out, fmt.Sprint([]byte(testPassword))) ||
			strings.Contains(out, fmt.Sprintf("%x", testPassword)) {
			t.Errorf("flow %s leaked: %s", verb, out)
		}
	}
}

// TestCtrlCMidEntryWipesThePassword quits the shell while the password is typed: the shell
// closes the flow, which wipes the bytes.
func TestCtrlCMidEntryWipesThePassword(t *testing.T) {
	var fl *flow
	_, a := apptest.NewApp(t)
	m := tuiapp.NewStandalone(&tuiapp.Env{App: a}, func(env *tuiapp.Env) tuiapp.Flow {
		fl = New(env, Deps{Supported: true}, true).(*flow)
		return fl
	})
	for _, k := range []tea.KeyMsg{
		{Type: tea.KeyEnter}, {Type: tea.KeyDown}, {Type: tea.KeyEnter}, {Type: tea.KeyEnter},
		{Type: tea.KeyRunes, Runes: []rune(testPassword)},
	} {
		m.Update(k)
	}
	if fl.pw == nil || fl.pw.count() != len([]rune(testPassword)) {
		t.Fatalf("not at the password step: %v", fl.pw)
	}
	full := fl.pw.v.b[:cap(fl.pw.v.b)]
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if m.ExitCode() != tuiapp.ExitCancelled || fl.pw != nil || !allZero(full) {
		t.Errorf("code=%d pw=%v zeroed=%v", m.ExitCode(), fl.pw, allZero(full))
	}
}
