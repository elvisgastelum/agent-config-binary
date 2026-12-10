package tuiapp

import (
	"runtime"
	"strings"
	"testing"
)

type fakeConsole struct {
	console bool
	pty     bool
	called  bool
}

func (f *fakeConsole) StdioIsConsole() bool { f.called = true; return f.console }
func (f *fakeConsole) StdioIsMSYSPty() bool { f.called = true; return f.pty }

func TestMintty(t *testing.T) {
	tests := []struct {
		name    string
		goos    string
		console bool
		pty     bool
		want    bool
	}{
		{"linux pty, no console", "linux", false, true, false},
		{"darwin pty, no console", "darwin", false, true, false},
		{"windows console", "windows", true, false, false},
		{"windows pipe", "windows", false, false, false},
		{"windows pty, no console", "windows", false, true, true},
		{"windows console and pty", "windows", true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &fakeConsole{console: tt.console, pty: tt.pty}
			term := Terminal{GOOS: tt.goos, Console: c}
			if got := term.Mintty(); got != tt.want {
				t.Errorf("Mintty() = %v, want %v", got, tt.want)
			}
			if tt.goos != "windows" && c.called {
				t.Error("Console consulted off Windows")
			}
		})
	}
}

func TestMinttyMessageNamesWhatToRun(t *testing.T) {
	for _, want := range []string{"Windows Terminal", "winpty agi"} {
		if !strings.Contains(MinttyMessage, want) {
			t.Errorf("MinttyMessage lacks %q", want)
		}
	}
	if !strings.HasSuffix(MinttyMessage, "\n") {
		t.Error("MinttyMessage does not end with a newline")
	}
}

func TestNewTerminalDescribesTheProcess(t *testing.T) {
	got := NewTerminal()
	if got.GOOS != runtime.GOOS {
		t.Errorf("GOOS = %q, want %q", got.GOOS, runtime.GOOS)
	}
	if _, ok := got.Console.(StdioConsole); !ok {
		t.Errorf("Console = %T, want StdioConsole", got.Console)
	}
}
