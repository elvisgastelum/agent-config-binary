package hookcmd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSettings(t *testing.T, dir, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

const agiHooks = `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"agi","args":["hook","guard"],"onFailure":"block"}]}]}}`

func found(string) (string, error)   { return "/usr/bin/agi", nil }
func missing(string) (string, error) { return "", errors.New("not found") }

func TestCheckProjectHooks(t *testing.T) {
	t.Run("no file", func(t *testing.T) {
		w, err := CheckProjectHooks(t.TempDir(), missing)
		if w != nil || err != nil {
			t.Errorf("got %v, %v", w, err)
		}
	})
	t.Run("hooks and agi resolvable", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, agiHooks)
		if w, err := CheckProjectHooks(dir, found); w != nil || err != nil {
			t.Errorf("got %v, %v", w, err)
		}
	})
	t.Run("hooks and agi missing", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, agiHooks)
		w, err := CheckProjectHooks(dir, missing)
		if err != nil || w == nil {
			t.Fatalf("got %v, %v", w, err)
		}
		if w.Settings != filepath.Join(dir, ".claude", "settings.json") {
			t.Errorf("Settings = %q", w.Settings)
		}
		for _, s := range []string{w.Settings, InstallCommand, InstallURL} {
			if !strings.Contains(w.Message, s) {
				t.Errorf("message lacks %q: %s", s, w.Message)
			}
		}
	})
	t.Run("other hooks only", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"node","args":["x.js"]},{"type":"command","command":"agi","args":["status"]},{"type":"command","command":"agi"}]}]}}`)
		if w, err := CheckProjectHooks(dir, missing); w != nil || err != nil {
			t.Errorf("got %v, %v", w, err)
		}
	})
	t.Run("invalid json", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, `{"hooks":`)
		if _, err := CheckProjectHooks(dir, missing); err == nil {
			t.Error("want an error")
		}
	})
}
