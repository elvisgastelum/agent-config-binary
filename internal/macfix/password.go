package macfix

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// errEmptyPassword never carries the password, only that it is missing.
var errEmptyPassword = errors.New("the password is empty")

func firstLine(text string) (string, error) {
	line, _, _ := strings.Cut(text, "\n")
	line = strings.TrimSuffix(line, "\r")
	if line == "" {
		return "", errEmptyPassword
	}
	return line, nil
}

// PasswordFromFile reads the password from the first line of a file. Errors name the path,
// never the content.
func PasswordFromFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", nodeReadError(path, err)
	}
	return firstLine(string(data))
}

// PasswordFromStdin reads the password from the first line of piped stdin.
func PasswordFromStdin(stdin io.Reader) (string, error) {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return "", fmt.Errorf("could not read stdin: %w", err)
	}
	return firstLine(string(data))
}

// nodeReadError words a failed read like readFileSync does.
func nodeReadError(path string, err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("ENOENT: no such file or directory, open '%s'", path)
	case errors.Is(err, fs.ErrPermission):
		return fmt.Errorf("EACCES: permission denied, open '%s'", path)
	}
	if st, serr := os.Stat(path); serr == nil && st.IsDir() {
		return errors.New("EISDIR: illegal operation on a directory, read")
	}
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return fmt.Errorf("%s '%s'", pe.Err, path)
	}
	return err
}

// PromptHidden asks question on errw and reads the password from the terminal on stdin without
// echoing it: the terminal is in raw mode while the password is typed, like the TypeScript CLI.
// Enter, Ctrl-D or the end of input finishes; Ctrl-C returns ErrCancelled.
func PromptHidden(question string, stdin io.Reader, errw io.Writer) (string, error) {
	f, ok := stdin.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return "", errors.New("no terminal to prompt on: use --password-file or --password-stdin")
	}
	_, _ = io.WriteString(errw, question)
	fd := int(f.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return "", fmt.Errorf("could not hide the typed password: %w", err)
	}
	pw, err := ReadHidden(f, func() { _ = term.Restore(fd, state) })
	_, _ = io.WriteString(errw, "\n")
	return pw, err
}

// ReadHidden reads a typed password one key at a time from a terminal already in raw mode,
// handling Enter, Ctrl-D, Ctrl-C and backspace as the TypeScript prompt does. restore runs
// before it returns. Nothing is ever written: what is typed is not echoed.
func ReadHidden(r io.Reader, restore func()) (string, error) {
	defer restore()
	typed := make([]byte, 0, 256)
	buf := make([]byte, 64)
	defer clear(buf)
	for {
		n, err := r.Read(buf)
		for _, b := range buf[:n] {
			switch b {
			case '\r', '\n', 0x04:
				return finishHidden(typed)
			case 0x03:
				clear(typed)
				return "", ErrCancelled
			case 0x7f, '\b':
				if len(typed) > 0 {
					_, size := utf8.DecodeLastRune(typed)
					clear(typed[len(typed)-size:])
					typed = typed[:len(typed)-size]
				}
			default:
				typed = append(typed, b)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return finishHidden(typed)
			}
			clear(typed)
			return "", err
		}
	}
}

func finishHidden(typed []byte) (string, error) {
	if len(typed) == 0 {
		return "", errEmptyPassword
	}
	pw := string(typed)
	clear(typed)
	return pw, nil
}
