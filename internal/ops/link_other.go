//go:build !windows

package ops

import (
	"io/fs"
	"os"
)

// retryFailedLinks keeps a record whose replaced link could not be put back in the manifest,
// so the next uninstall retries it. POSIX keeps the TypeScript behaviour: the record goes.
const retryFailedLinks = false

// restoreLink puts back a symlink that agent-config replaced. dir says the link held a
// directory; only the Windows fallback needs it.
func restoreLink(target, path string, _ bool) error { return os.Symlink(target, path) }

// isLink reports whether fi (from Lstat of path) is a symbolic link.
func isLink(_ string, fi fs.FileInfo) bool { return fi.Mode()&fs.ModeSymlink != 0 }
