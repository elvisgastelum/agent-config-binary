package selfupdate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// staleLock is how old an update lock must be before another agi may take it over.
const staleLock = 10 * time.Minute

// swapFS is the file system the Windows swap works on, so tests can drive it on any OS.
type swapFS interface {
	Rename(oldpath, newpath string) error
	Remove(name string) error
	Lstat(name string) (fs.FileInfo, error)
	ReadFile(name string) ([]byte, error)
	// CopyFile creates dst exclusively, like copyFile.
	CopyFile(src, dst string) error
	// WriteTemp creates a unique file in dir, writes data to it and returns its path.
	WriteTemp(dir, pattern string, data []byte) (string, error)
	// Glob returns the paths that match pattern.
	Glob(pattern string) ([]string, error)
	// CreateExcl creates an empty file and fails when it exists.
	CreateExcl(name string) error
}

// osFS is swapFS on the real file system.
type osFS struct {
	// retryRemove retries Remove on a transient sharing error. Only install sets it: start-up
	// cleanup and the lock code must not wait, because a still-running old agi.exe makes a
	// removal fail and the next start retries it, so a hook start never waits on it.
	retryRemove bool
}

func (o osFS) Remove(name string) error {
	if o.retryRemove {
		return retryTransient(func() error { return os.Remove(name) }, time.Now, time.Sleep)
	}
	return os.Remove(name)
}

// Rename retries a transient Windows sharing error (see retryTransient).
func (osFS) Rename(oldpath, newpath string) error {
	return retryTransient(func() error { return os.Rename(oldpath, newpath) }, time.Now, time.Sleep)
}

// transientRetry bounds how long retryTransient retries one operation.
const transientRetry = 3 * time.Second

// retryTransient runs op and, while it fails with a transient Windows sharing error, runs it
// again with a backoff from 10 to 50 ms until transientRetry has passed. A virus scanner,
// the image loader or the launcher reading the target can hold a file open for a moment.
// Any other error returns at once. op must leave nothing changed when it fails.
func retryTransient(op func() error, now func() time.Time, sleep func(time.Duration)) error {
	deadline := now().Add(transientRetry)
	delay := 10 * time.Millisecond
	for {
		err := op()
		if err == nil || !transientWindowsError(err) {
			return err
		}
		if !now().Add(delay).Before(deadline) {
			return fmt.Errorf("%w (still in use after %s: a security scanner or another process may be holding the file)", err, transientRetry)
		}
		sleep(delay)
		delay = min(2*delay, 50*time.Millisecond)
	}
}

// transientWindowsError reports ERROR_ACCESS_DENIED (5), ERROR_SHARING_VIOLATION (32) and
// ERROR_LOCK_VIOLATION (33).
func transientWindowsError(err error) bool {
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 5 || errno == 32 || errno == 33)
}

func (osFS) Lstat(name string) (fs.FileInfo, error) {
	return os.Lstat(name)
}
func (osFS) ReadFile(name string) ([]byte, error)  { return os.ReadFile(name) }
func (osFS) Glob(pattern string) ([]string, error) { return filepath.Glob(pattern) }

// CopyFile is copyFile plus a flush, so a power loss after the rename that follows never
// leaves a named but unwritten exe, retried like Rename. osFS runs only on Windows, so
// copyFile stays as it is.
func (osFS) CopyFile(src, dst string) error {
	return retryTransient(func() error { return syncedCopy(src, dst) }, time.Now, time.Sleep)
}

// syncedCopy copies src to a new dst and flushes it; on failure dst does not exist.
func syncedCopy(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, in)
	if err := errors.Join(cerr, out.Sync(), out.Close()); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func (osFS) WriteTemp(dir, pattern string, data []byte) (string, error) {
	out, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return "", err
	}
	name := out.Name()
	_, werr := out.Write(data)
	if err := errors.Join(werr, out.Sync(), out.Close()); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

func (osFS) CreateExcl(name string) error {
	out, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return out.Close()
}

func exists(f swapFS, name string) bool {
	_, err := f.Lstat(name)
	return err == nil
}

func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

// resolveTarget returns target when it exists and names one of paths, and "" otherwise: a
// missing or unparsable target file, or one that names another agi, is left alone.
func resolveTarget(f swapFS, target string, names ...string) string {
	if target == "" {
		return ""
	}
	data, err := f.ReadFile(target)
	if err != nil {
		return ""
	}
	named, err := hookcmd.ParseShimTarget(data)
	if err != nil {
		return ""
	}
	for _, n := range names {
		if samePath(named, n) {
			return target
		}
	}
	return ""
}

// targetNames reports whether the launcher target file names path.
func targetNames(f swapFS, target, path string) bool {
	data, err := f.ReadFile(target)
	if err != nil {
		return false
	}
	named, err := hookcmd.ParseShimTarget(data)
	return err == nil && samePath(named, path)
}

// writeTarget points the launcher target at path. It writes a temporary file beside the target
// and renames it over the target, so a crash leaves the old or the new content, never a partial one.
func writeTarget(f swapFS, target, path string) error {
	tmp, err := f.WriteTemp(filepath.Dir(target), ".agi.target-*", []byte(LauncherTargetContent(path)))
	if err != nil {
		return fmt.Errorf("could not write the launcher target %s: %w", target, err)
	}
	if err := f.Rename(tmp, target); err != nil {
		_ = f.Remove(tmp)
		return fmt.Errorf("could not write the launcher target %s: %w", target, err)
	}
	return nil
}

// windowsSwap replaces exe with newBin and keeps the previous binary at backup. A running exe
// cannot be overwritten but can be renamed, so the new binary is staged beside it, the old one
// moves aside and the new one moves in. When target is not "", the launcher target names a
// complete runnable binary at every step: the old exe, then the staged one, then the new exe.
// Until the new binary is at exe, exe or backup holds the old one.
//
// A failure of the final target write leaves the new exe in place and tries windowsRestore; if
// that fails too, the launcher still runs the staged copy, and the next start repairs it.
func windowsSwap(f swapFS, exe, newBin, backup, target string) error {
	staged, part := exe+".new", exe+".copy"
	for _, leftover := range []string{staged, part} {
		if exists(f, leftover) {
			if err := f.Remove(leftover); err != nil {
				return fmt.Errorf("could not remove the leftover %s: %w", leftover, err)
			}
		}
	}
	if err := f.Rename(newBin, staged); err != nil {
		return fmt.Errorf("could not stage %s: %w", staged, err)
	}
	if target != "" {
		if err := writeTarget(f, target, staged); err != nil {
			_ = f.Remove(staged)
			return err
		}
	}
	if err := f.Rename(exe, backup); err != nil {
		var undo []error
		if target != "" {
			undo = append(undo, writeTarget(f, target, exe))
		}
		undo = append(undo, f.Remove(staged))
		return joinUndo(fmt.Errorf("could not move %s aside: %w", exe, err), undo)
	}
	// A copy, not a hard link: a link would be the running exe itself, and staged could not be
	// deleted while any agi runs. The copy goes to a side file and is renamed in, so a crash
	// never leaves a truncated exe; exe is absent here, so the rename is atomic.
	err := f.CopyFile(staged, part)
	if err == nil {
		err = f.Rename(part, exe)
	}
	if err != nil {
		var undo []error
		// A failed CopyFile has already removed part.
		if rerr := f.Remove(part); rerr != nil && !errors.Is(rerr, fs.ErrNotExist) {
			undo = append(undo, rerr)
		}
		if rerr := f.Rename(backup, exe); rerr != nil {
			undo = append(undo, rerr)
		}
		if target != "" {
			undo = append(undo, writeTarget(f, target, exe))
		}
		undo = append(undo, f.Remove(staged))
		return joinUndo(fmt.Errorf("could not install %s: %w", exe, err), undo)
	}
	if target != "" {
		if err := writeTarget(f, target, exe); err != nil {
			rerr := windowsRestore(f, exe, backup, target)
			return joinUndo(err, []error{rerr})
		}
	}
	// A hook may be running the staged copy; the next start removes it.
	_ = f.Remove(staged)
	return nil
}

// joinUndo adds the errors of the undo steps to cause.
func joinUndo(cause error, undo []error) error {
	if err := errors.Join(undo...); err != nil {
		return fmt.Errorf("%w (and undoing it failed: %v)", cause, err)
	}
	return cause
}

// windowsRestore puts backup back at exe after the new exe failed its check or the receipt
// write failed. The launcher target names backup while exe is replaced, so hooks keep working.
func windowsRestore(f swapFS, exe, backup, target string) error {
	if target != "" {
		if err := writeTarget(f, target, backup); err != nil {
			return err
		}
	}
	// The new exe is not running, so it can be removed before the move.
	if err := f.Remove(exe); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := f.Rename(backup, exe); err != nil {
		return err
	}
	if target != "" {
		if err := writeTarget(f, target, exe); err != nil {
			return fmt.Errorf("%w (the launcher target names %s, which no longer exists)", err, backup)
		}
	}
	_ = f.Remove(exe + ".new")
	return nil
}

// lockFresh reports whether the lock file was written recently enough to belong to a live update.
func lockFresh(info fs.FileInfo, now time.Time) bool {
	return info.ModTime().After(now.Add(-staleLock))
}

// acquireUpdateLock creates lock, a file that exists while an update swaps. A lock older than
// staleLock is left by a crashed update and is taken over.
func acquireUpdateLock(f swapFS, lock string, now time.Time) (func(), error) {
	release := func() { _ = f.Remove(lock) }
	err := f.CreateExcl(lock)
	if err == nil {
		return release, nil
	}
	if !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("could not create %s: %w", lock, err)
	}
	info, serr := f.Lstat(lock)
	if serr == nil && lockFresh(info, now) {
		return nil, fmt.Errorf("another agi update is running (remove %s if none is)", lock)
	}
	if err := f.Remove(lock); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("could not remove the stale %s: %w", lock, err)
	}
	if err := f.CreateExcl(lock); err != nil {
		return nil, fmt.Errorf("could not create %s: %w", lock, err)
	}
	return release, nil
}

// cleanupAfterUpdate finishes a Windows update on the next start: it repairs a swap a crash
// interrupted, points the launcher target at exe and deletes the old and staged binaries. A
// binary that is still in use stays until a later start.
func cleanupAfterUpdate(f swapFS, exe, target string, now time.Time) error {
	backup, staged, lock, part := exe+".old", exe+".new", exe+".updating", exe+".copy"
	hasBackup, hasStaged, hasPart := exists(f, backup), exists(f, staged), exists(f, part)
	lockInfo, lerr := f.Lstat(lock)
	if !hasBackup && !hasStaged && !hasPart && lerr != nil {
		return nil
	}
	if lerr == nil {
		if lockFresh(lockInfo, now) {
			return nil
		}
		_ = f.Remove(lock)
	}
	if hasPart {
		// A copy a crash cut short is never a binary to run.
		_ = f.Remove(part)
	}
	if !exists(f, exe) {
		// A crash between moving exe aside and moving the new one in. The receipt still names
		// the old version, so the old binary goes back.
		switch {
		case hasBackup:
			if err := f.Rename(backup, exe); err != nil {
				return err
			}
			hasBackup = false
		case hasStaged:
			if err := f.Rename(staged, exe); err != nil {
				return err
			}
			hasStaged = false
		}
	}
	t := resolveTarget(f, target, exe, staged, backup)
	if t != "" && hasBackup && exists(f, exe) && targetNames(f, t, backup) {
		// A windowsRestore was interrupted after it pointed the target at backup: finish it.
		// While exe is in use the removal fails, and the next start retries.
		if err := f.Remove(exe); err != nil {
			return nil
		}
		if err := f.Rename(backup, exe); err != nil {
			return err
		}
		hasBackup = false
	}
	if t != "" && exists(f, exe) && !targetNames(f, t, exe) {
		if err := writeTarget(f, t, exe); err != nil {
			return err
		}
	}
	// Temp files a crashed target write left behind.
	if target != "" {
		if tmps, err := f.Glob(filepath.Join(filepath.Dir(target), ".agi.target-*")); err == nil {
			for _, tmp := range tmps {
				_ = f.Remove(tmp)
			}
		}
	}
	// Both removals fail while a process still runs the file; the next start retries.
	if hasBackup {
		_ = f.Remove(backup)
	}
	if hasStaged {
		_ = f.Remove(staged)
	}
	return nil
}

// trimUpdateSuffix strips a ".new" or ".old" suffix: the launcher may have started the staged
// or the aside binary.
func trimUpdateSuffix(exe string) string {
	if len(exe) > 4 {
		if s := exe[len(exe)-4:]; strings.EqualFold(s, ".new") || strings.EqualFold(s, ".old") {
			return exe[:len(exe)-4]
		}
	}
	return exe
}

// CleanupAfterUpdate finishes a Windows self-update on the start after it: it deletes the
// previous agi.exe that the update renamed aside (and a leftover staged one), repairs a swap
// a crash interrupted, and points the launcher target back at agi.exe. It does nothing off
// Windows, and nothing while an update is running. Errors are returned for tests; agi ignores them.
func CleanupAfterUpdate(env paths.Paths) error {
	if runtime.GOOS != "windows" {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return cleanupAfterUpdate(osFS{}, trimUpdateSuffix(exe), LauncherTargetPath(env), time.Now())
}
