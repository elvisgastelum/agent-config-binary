package manifest

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

func TestStamp(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 11, 12, 345e6, time.UTC)
	got := Stamp(at)
	if got != "2026-12-02T10-11-12-345Z" {
		t.Errorf("got %q", got)
	}
	if !regexp.MustCompile("^" + StampPattern + "$").MatchString(got) {
		t.Error("stamp does not match StampPattern")
	}
	local := at.In(time.FixedZone("x", 5*3600))
	if Stamp(local) != got {
		t.Errorf("non-UTC time gave %q", Stamp(local))
	}
}

func TestVolatileRecordFields(t *testing.T) {
	f := VolatileRecordFields()
	f[0] = "x"
	if VolatileRecordFields()[0] != "backup" {
		t.Error("result must be a copy")
	}
}

func TestBackupFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src", "a.txt")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("hello"), 0o640); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(src, 0o751); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 2, 10, 11, 12, 345e6, time.UTC)
	backups := filepath.Join(dir, "backups")
	dest, err := BackupFile(backups, src, now)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := BackupRel(src)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(backups, "2026-12-02T10-11-12-345Z", rel); dest != want {
		t.Errorf("dest %q want %q", dest, want)
	}
	if got := readFile(t, dest); got != "hello" {
		t.Errorf("content %q", got)
	}
	if st, _ := os.Stat(dest); runtime.GOOS != "windows" && st.Mode().Perm() != 0o751 {
		t.Errorf("mode %v", st.Mode())
	}

	// overwrite, and a symlinked source copies the content it points at
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink(src, link); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(src, 0o600); err != nil {
		t.Fatal(err)
	}
	d2, err := BackupFile(backups, link, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, d2); got != "new" {
		t.Errorf("symlink content %q", got)
	}
	if _, err := BackupFile(backups, src, now); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, dest); got != "new" {
		t.Errorf("overwritten content %q", got)
	}
	if st, _ := os.Stat(dest); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("overwritten mode %v", st.Mode())
	}
	if _, err := BackupFile(backups, filepath.Join(dir, "missing"), now); err == nil {
		t.Error("missing source: want error")
	}
}

func TestResolveBackup(t *testing.T) {
	tmp := t.TempDir()
	p := paths.New(map[string]string{"HOME": tmp, "XDG_STATE_HOME": filepath.Join(tmp, "state")}, paths.Posix(), func() string { return tmp })
	legacy := filepath.Join(tmp, "state", "model-ladder")
	current := filepath.Join(tmp, "state", "agent-config")

	existing := filepath.Join(tmp, "kept.txt")
	if err := os.WriteFile(existing, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveBackup(p, existing); got != existing {
		t.Errorf("existing: %q", got)
	}
	cases := map[string]string{
		filepath.Join(legacy, "backups", "s", "a.md"): filepath.Join(current, "backups", "s", "a.md"),
		filepath.Join(tmp, "elsewhere", "a.md"):       filepath.Join(tmp, "elsewhere", "a.md"),
		filepath.Join(legacy+"x", "backups", "a.md"):  filepath.Join(legacy+"x", "backups", "a.md"),
		legacy: legacy,
	}
	for in, want := range cases {
		if got := ResolveBackup(p, in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	// a legacy path that still exists is left alone
	legacyBackups := filepath.Join(legacy, "backups")
	if err := os.MkdirAll(legacyBackups, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveBackup(p, legacyBackups); got != legacyBackups {
		t.Errorf("existing legacy: %q", got)
	}
}

func TestBackupRelWindows(t *testing.T) {
	cases := []struct {
		in, want string
		windows  bool
		err      bool
	}{
		{`C:\Users\x\.claude\settings.json`, `C\Users\x\.claude\settings.json`, true, false},
		{`D:\a`, `D\a`, true, false},
		{`c:/a/b`, `c\a\b`, true, false},
		{`\\server\share\dir\f`, `UNC\server\share\dir\f`, true, false},
		{`\\?\C:\x`, "", true, true},
		{`\\.\pipe\x`, "", true, true},
		{"/home/u/a", "home/u/a", false, false},
	}
	for _, c := range cases {
		got, err := backupRel(c.in, c.windows)
		if c.err {
			if err == nil {
				t.Errorf("backupRel(%q, %v): want error, got %q", c.in, c.windows, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("backupRel(%q, %v) = %q, %v; want %q", c.in, c.windows, got, err, c.want)
		}
	}
}

func TestBackupRestoreWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("needs a Windows drive-letter path")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(src, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 2, 10, 11, 12, 345e6, time.UTC)
	backups := filepath.Join(dir, "backups")
	dest, err := BackupFile(backups, src, now)
	if err != nil {
		t.Fatal(err)
	}
	rel, err := BackupRel(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel) < 2 || rel[1] != '\\' || rel[0] < 'A' || (rel[0] > 'Z' && rel[0] < 'a') || rel[0] > 'z' {
		t.Errorf("rel %q does not start with a drive letter folder", rel)
	}
	if want := filepath.Join(backups, Stamp(now), rel); dest != want {
		t.Errorf("dest %q want %q", dest, want)
	}
	if got := readFile(t, dest); got != "hello" {
		t.Errorf("content %q", got)
	}

	file := filepath.Join(dir, "manifest.json")
	m := &Manifest{Records: []*Record{{Kind: "file", Path: src, Backup: &dest}}}
	if err := Save(file, m); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Records) != 1 || loaded.Records[0].Backup == nil || *loaded.Records[0].Backup != dest {
		t.Errorf("backup not preserved: %+v", loaded.Records)
	}
}
