package manifest

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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

// BackupFile copies path to <backupsDir>/<stamp>/<BackupRel(path)> and returns the
// destination. Like fs.copyFileSync it follows a symlinked source, overwrites the destination
// and gives it the source's permission bits.
func BackupFile(backupsDir, path string, now time.Time) (string, error) {
	rel, err := BackupRel(path)
	if err != nil {
		return "", err
	}
	dest := filepath.Join(backupsDir, Stamp(now), rel)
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

// BackupRel is where a copy of path goes under a backup stamp. On POSIX it is the path
// without its leading slashes, as in the TypeScript tool. On Windows (docs/windows.md) the
// volume becomes the first folder: C:\x goes to C\x, and \\server\share\x to
// UNC\server\share\x; a \\?\ or \\.\ path is refused.
func BackupRel(path string) (string, error) {
	return backupRel(path, runtime.GOOS == "windows")
}

func backupRel(path string, windows bool) (string, error) {
	if !windows {
		return strings.TrimLeft(path, "/"), nil
	}
	p := strings.ReplaceAll(path, "/", `\`)
	if strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return "", fmt.Errorf(`cannot back up %s: paths starting with \\?\ or \\.\ are not supported`, path)
	}
	if strings.HasPrefix(p, `\\`) {
		return `UNC\` + strings.TrimLeft(p, `\`), nil
	}
	if len(p) >= 2 && p[1] == ':' && isDriveLetter(p[0]) {
		return p[:1] + `\` + strings.TrimLeft(p[2:], `\`), nil
	}
	return strings.TrimLeft(p, `\`), nil
}

func isDriveLetter(c byte) bool { return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') }

// ResolveBackup maps a backup path recorded under the legacy state directory onto the
// current one when the recorded path is gone.
func ResolveBackup(p paths.Paths, backup string) string {
	if _, err := os.Stat(backup); err == nil {
		return backup
	}
	legacy := p.LegacyDirs().State
	if !strings.HasPrefix(backup, legacy+string(filepath.Separator)) {
		return backup
	}
	return p.StatePaths().Dir + backup[len(legacy):]
}
