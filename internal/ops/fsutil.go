package ops

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf16"

	"github.com/elvisgastelum/agent-config/internal/manifest"
)

// Sha256 is the hex SHA-256 of text.
func Sha256(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// readText returns the file's text; any read error (missing, a directory, ...) is absent.
func readText(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return string(data), true
}

// readPtr is readText with nil for absent.
func readPtr(path string) *string {
	text, ok := readText(path)
	if !ok {
		return nil
	}
	return &text
}

// writeAtomic writes through symlinks (dotfile managers link these files) and keeps the
// existing file's permissions, so a private settings.json stays private. executable adds the
// execute bits.
func (e *Engine) writeAtomic(path, text string, executable bool) error {
	target := path
	var mode os.FileMode
	known := false
	if real, err := filepath.EvalSymlinks(path); err == nil {
		target = real
		if st, err := os.Stat(real); err == nil {
			mode = st.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
			known = true
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o777); err != nil {
		return err
	}
	tmp := target + ".agent-config-tmp"
	write := e.writeFile
	if write == nil {
		write = os.WriteFile
	}
	if err := write(tmp, []byte(text), 0o666); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	switch {
	case executable:
		if !known {
			mode = 0o644
		}
		if err := os.Chmod(tmp, mode|0o111); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	case known:
		if err := os.Chmod(tmp, mode); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// exists reports whether path exists, following symlinks.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// missingDirs lists the directories from dir upward that do not exist yet, deepest first.
func missingDirs(dir string) []string {
	dirs := []string{}
	for d := dir; !exists(d) && filepath.Dir(d) != d; d = filepath.Dir(d) {
		dirs = append(dirs, d)
	}
	return dirs
}

// isDangling reports a symlink whose target no longer exists. Only a target that is truly
// missing counts: a loop or an unreadable target is a live link the user still owns.
func isDangling(path string) bool {
	st, err := os.Lstat(path)
	if err != nil || !isLink(path, st) {
		return false
	}
	_, err = os.Stat(path)
	// fs.ErrNotExist is ENOENT on POSIX, and also ERROR_PATH_NOT_FOUND on Windows.
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// danglingLinks lists the broken symlinks on a target path: the file itself or a parent
// directory. An older installer may have linked a skill folder into a checkout that is gone;
// nothing can be written through it.
func danglingLinks(path string) []string {
	var found []string
	for p := path; filepath.Dir(p) != p; p = filepath.Dir(p) {
		if isDangling(p) {
			found = append(found, p)
		}
	}
	return found
}

// replaceDanglingLinks removes the broken symlinks on a path and returns them, so uninstall
// can put them back.
func replaceDanglingLinks(path string) ([]manifest.ReplacedLink, error) {
	var links []manifest.ReplacedLink
	for _, link := range danglingLinks(path) {
		target, err := os.Readlink(link)
		if err != nil {
			return links, err
		}
		if err := os.Remove(link); err != nil {
			return links, err
		}
		links = append(links, manifest.ReplacedLink{Path: link, Target: target})
	}
	return links, nil
}

// underLink reports whether p is the link or inside it.
func underLink(p, link string) bool {
	return p == link || strings.HasPrefix(p, link+string(filepath.Separator))
}

// jsTrim trims like JavaScript String.prototype.trim.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return r != '\u0085' && (unicode.IsSpace(r) || r == '\uFEFF')
	})
}

// jsLen is the JavaScript string length, which sorts paths the way the TypeScript tool does.
func jsLen(s string) int { return len(utf16.Encode([]rune(s))) }

// strPtr returns a pointer to s.
func strPtr(s string) *string { return &s }

// boolPtr returns a pointer to b.
func boolPtr(b bool) *bool { return &b }

// truthy reports a present, non-empty optional string, like a JavaScript truthiness test.
func truthy(s *string) bool { return s != nil && *s != "" }
