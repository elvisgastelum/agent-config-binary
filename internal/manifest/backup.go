package manifest

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// StampPattern matches a backup directory stamp such as 2026-12-02T10-11-12-345Z. The stamp
// depends on when it was taken, so golden normalizers replace it.
const StampPattern = `\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2}-\d{3}Z`

// VolatileRecordFields are the record fields whose values depend on when, or by which
// agent-config version, the record was written.
func VolatileRecordFields() []string { return []string{"backup", "version"} }

// Stamp is new Date().toISOString() with ':' and '.' replaced by '-'.
func Stamp(t time.Time) string {
	s := t.UTC().Format("2006-01-02T15:04:05.000Z")
	return strings.NewReplacer(":", "-", ".", "-").Replace(s)
}

// BackupFile copies path to <backupsDir>/<stamp>/<path without leading slashes> and returns
// the destination. Like fs.copyFileSync it follows a symlinked source, overwrites the
// destination and gives it the source's permission bits.
func BackupFile(backupsDir, path string, now time.Time) (string, error) {
	dest := filepath.Join(backupsDir, Stamp(now), strings.TrimLeft(path, "/"))
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	st, err := src.Stat()
	if err != nil {
		return "", err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, src); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Chmod(st.Mode().Perm()); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return dest, nil
}

// ResolveBackup maps a backup path recorded under the legacy state directory onto the
// current one when the recorded path is gone.
func ResolveBackup(p paths.Paths, backup string) string {
	if _, err := os.Stat(backup); err == nil {
		return backup
	}
	legacy := p.LegacyDirs().State
	if !strings.HasPrefix(backup, legacy+"/") {
		return backup
	}
	return p.StatePaths().Dir + backup[len(legacy):]
}
