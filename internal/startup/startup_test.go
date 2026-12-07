package startup

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

func snapshot(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out = append(out, path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func newPaths(home string) paths.Paths {
	return paths.New(map[string]string{"HOME": home}, paths.Posix(), nil)
}

func TestRefusesOlderLayoutWithoutChangingDisk(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config", "model-ladder"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, home)
	var w bytes.Buffer
	err := Check(newPaths(home), &w)
	var refused *RefusedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Message, "older than 0.26") {
		t.Fatalf("err = %v", err)
	}
	if w.Len() != 0 {
		t.Errorf("wrote %q", w.String())
	}
	if after := snapshot(t, home); !reflect.DeepEqual(before, after) {
		t.Errorf("tree changed: %v -> %v", before, after)
	}
}

func TestNoticeForTSInstall(t *testing.T) {
	home := t.TempDir()
	p := newPaths(home)
	m := p.StatePaths().Manifest
	if err := os.MkdirAll(filepath.Dir(m), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := `{"kind":"file","runtime":"claude","component":"c","path":"/p","label":"l","version":"0.26.0"}`
	if err := os.WriteFile(m, []byte(`{"version":1,"records":[`+rec+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var w bytes.Buffer
	if err := Check(p, &w); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(w.String(), "agent-config: notice:"); got != 1 {
		t.Errorf("notice count = %d: %q", got, w.String())
	}
}

func TestCleanHomeWritesNothing(t *testing.T) {
	var w bytes.Buffer
	if err := Check(newPaths(t.TempDir()), &w); err != nil || w.Len() != 0 {
		t.Errorf("err=%v out=%q", err, w.String())
	}
}
