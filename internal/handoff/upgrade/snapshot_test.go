package upgrade

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRestoreSkipsUnchangedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop writes on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	d := t.TempDir()
	f := filepath.Join(d, "f")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newSnapshot(filepath.Join(t.TempDir(), "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.add(f); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(d, 0o755) })
	if err := s.restore(); err != nil {
		t.Fatalf("restore() = %v, want nil", err)
	}
	if got, _ := os.ReadFile(f); string(got) != "x" {
		t.Errorf("content = %q, want %q", got, "x")
	}
}

func TestRestoreRewritesChangedFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop writes on windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	d := t.TempDir()
	f := filepath.Join(d, "f")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := newSnapshot(filepath.Join(t.TempDir(), "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.add(f); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.restore(); err != nil {
		t.Fatalf("restore() = %v, want nil", err)
	}
	if got, _ := os.ReadFile(f); string(got) != "x" {
		t.Errorf("content = %q, want %q", got, "x")
	}
}
