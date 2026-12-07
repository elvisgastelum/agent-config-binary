package macfix_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/macfix"
)

func TestPasswordFromFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got, err := macfix.PasswordFromFile(write("a", "hunter2\nsecond\n")); got != "hunter2" || err != nil {
		t.Errorf("first line = %q, %v", got, err)
	}
	if got, err := macfix.PasswordFromFile(write("b", "hunter2\r\nsecond\r\n")); got != "hunter2" || err != nil {
		t.Errorf("CRLF = %q, %v", got, err)
	}
	if _, err := macfix.PasswordFromFile(write("c", "")); err == nil || err.Error() != "the password is empty" {
		t.Errorf("empty file: %v", err)
	}
	if _, err := macfix.PasswordFromFile(write("d", "\nhunter2\n")); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("blank first line: %v", err)
	}
	missing := filepath.Join(dir, "nope")
	_, err := macfix.PasswordFromFile(missing)
	if err == nil || !strings.HasPrefix(err.Error(), "ENOENT") || !strings.Contains(err.Error(), missing) {
		t.Errorf("missing file: %v", err)
	}
}

func TestPasswordFromStdin(t *testing.T) {
	if got, err := macfix.PasswordFromStdin(strings.NewReader("hunter2\nignored\n")); got != "hunter2" || err != nil {
		t.Errorf("first line = %q, %v", got, err)
	}
	if got, err := macfix.PasswordFromStdin(strings.NewReader("hunter2\r\nignored")); got != "hunter2" || err != nil {
		t.Errorf("CRLF = %q, %v", got, err)
	}
	if got, err := macfix.PasswordFromStdin(strings.NewReader("hunter2")); got != "hunter2" || err != nil {
		t.Errorf("no newline = %q, %v", got, err)
	}
	if _, err := macfix.PasswordFromStdin(strings.NewReader("")); err == nil || err.Error() != "the password is empty" {
		t.Errorf("empty stdin: %v", err)
	}
	if _, err := macfix.PasswordFromStdin(strings.NewReader("\nhunter2\n")); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("blank first line: %v", err)
	}
}

func TestReadHidden(t *testing.T) {
	for _, c := range []struct {
		name, in, want, wantErr string
		cancelled               bool
	}{
		{name: "carriage return", in: "abc\r", want: "abc"},
		{name: "newline", in: "abc\n", want: "abc"},
		{name: "ctrl-d", in: "abc\x04", want: "abc"},
		{name: "backspace", in: "ab\x7fc\n", want: "ac"},
		{name: "ctrl-h", in: "ab\bc\n", want: "ac"},
		{name: "backspace on nothing", in: "\x7fab\n", want: "ab"},
		{name: "multibyte backspace", in: "añ\x7fb\n", want: "ab"},
		{name: "ctrl-c", in: "\x03", cancelled: true},
		{name: "ctrl-c after typing", in: "abc\x03", cancelled: true},
		{name: "eof", in: "", wantErr: "the password is empty"},
		{name: "enter alone", in: "\n", wantErr: "the password is empty"},
		{name: "eof after typing", in: "secret", want: "secret"},
	} {
		t.Run(c.name, func(t *testing.T) {
			restored := 0
			got, err := macfix.ReadHidden(bytes.NewReader([]byte(c.in)), func() { restored++ })
			switch {
			case c.cancelled:
				if !errors.Is(err, macfix.ErrCancelled) || got != "" {
					t.Errorf("got %q, %v", got, err)
				}
			case c.wantErr != "":
				if err == nil || err.Error() != c.wantErr {
					t.Errorf("err = %v", err)
				}
			default:
				if err != nil || got != c.want {
					t.Errorf("got %q, %v", got, err)
				}
			}
			if restored != 1 {
				t.Errorf("restore called %d times", restored)
			}
		})
	}
}

func TestPromptHiddenWithoutATerminalWritesNothing(t *testing.T) {
	var errw bytes.Buffer
	pw, err := macfix.PromptHidden("Admin password: ", strings.NewReader("hunter2\n"), &errw)
	if err == nil || !strings.Contains(err.Error(), "no terminal to prompt on") || pw != "" {
		t.Errorf("got %q, %v", pw, err)
	}
	if errw.Len() != 0 {
		t.Errorf("wrote %q", errw.String())
	}
}

// errAfter returns its bytes with a non-EOF read error.
type errAfter struct{ data string }

func (r *errAfter) Read(p []byte) (int, error) {
	return copy(p, r.data), errors.New("read failed")
}

func TestReadHiddenReadErrorRestoresAndKeepsTheTypedTextOut(t *testing.T) {
	restored := 0
	pw, err := macfix.ReadHidden(&errAfter{"hunter2"}, func() { restored++ })
	if pw != "" || err == nil || strings.Contains(err.Error(), "hunter2") || restored != 1 {
		t.Errorf("pw=%q err=%v restored=%d", pw, err, restored)
	}
}
