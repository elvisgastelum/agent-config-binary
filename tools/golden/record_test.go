package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckOut(t *testing.T) {
	cases := []struct {
		name    string
		setup   func(t *testing.T, base string) string
		wantErr bool
	}{
		{"ancestor of repo", func(t *testing.T, base string) string { return base }, true},
		{"equal to repo", func(t *testing.T, base string) string { return filepath.Join(base, "repo") }, true},
		{"equal to home", func(t *testing.T, base string) string { return filepath.Join(base, "home") }, true},
		{"empty dir", func(t *testing.T, base string) string {
			p := filepath.Join(base, "out")
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			return p
		}, false},
		{"nonexistent", func(t *testing.T, base string) string { return filepath.Join(base, "nope", "out") }, false},
		{"non-empty without _blobs", func(t *testing.T, base string) string {
			p := filepath.Join(base, "out")
			if err := os.MkdirAll(p, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(p, "file"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		}, true},
		{"with _blobs", func(t *testing.T, base string) string {
			p := filepath.Join(base, "out")
			if err := os.MkdirAll(filepath.Join(p, "_blobs"), 0o755); err != nil {
				t.Fatal(err)
			}
			return p
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			repo, home := filepath.Join(base, "repo"), filepath.Join(base, "home")
			if err := os.MkdirAll(repo, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(home, 0o755); err != nil {
				t.Fatal(err)
			}
			err := checkOut(tc.setup(t, base), repo, home)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestCheckReapply(t *testing.T) {
	cases := []struct {
		name    string
		stdout  string
		wantErr bool
	}{
		{"unchanged and skip", `{"plan":[{"action":"unchanged"},{"action":"skip"}]}`, false},
		{"create fails", `{"plan":[{"action":"unchanged"},{"action":"create"}]}`, true},
		{"missing plan", `{}`, true},
		{"empty plan", `{"plan":[]}`, true},
		{"not json", `nope`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkReapply(tc.stdout); (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}
