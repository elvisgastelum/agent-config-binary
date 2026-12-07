package selfupdate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

// swap replaces exe with newBin and keeps the previous binary at backup.
//
// On Linux and macOS the previous binary is hard-linked (or copied) to backup
// first and newBin is then renamed over exe, so exe always names a complete
// binary. Windows cannot rename over a running executable, but it can rename
// the running one aside: exe moves to backup, newBin moves to exe, and the
// first move is undone if the second fails.
// backup must not exist (see stashBackup).
func swap(exe, newBin, backup string) error {
	if runtime.GOOS == "windows" {
		if err := os.Rename(exe, backup); err != nil {
			return fmt.Errorf("could not move %s aside: %w", exe, err)
		}
		if err := os.Rename(newBin, exe); err != nil {
			if rerr := os.Rename(backup, exe); rerr != nil {
				return fmt.Errorf("could not install %s: %w (and restoring it failed: %v)", exe, err, rerr)
			}
			return fmt.Errorf("could not install %s: %w", exe, err)
		}
		return nil
	}
	if err := os.Link(exe, backup); err != nil {
		if cerr := copyFile(exe, backup); cerr != nil {
			return fmt.Errorf("could not keep the previous binary as %s: %w", backup, cerr)
		}
	}
	if err := os.Rename(newBin, exe); err != nil {
		_ = os.Remove(backup)
		return fmt.Errorf("could not install %s: %w", exe, err)
	}
	return nil
}

// restore puts backup back at exe after a failed swap. The backup is moved,
// so it is gone afterwards.
func restore(exe, backup string) error {
	if runtime.GOOS == "windows" {
		// The new exe is not running, so it can be removed before the move.
		if err := os.Remove(exe); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return os.Rename(backup, exe)
}

// stashBackup moves a backup left by an earlier update into dir and returns
// its new path, or "" when there is none. Anything but a regular file or
// symlink there stops the update before it changes anything.
func stashBackup(backup, dir string) (string, error) {
	st, err := os.Lstat(backup)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() && st.Mode()&fs.ModeSymlink == 0 {
		return "", fmt.Errorf("%s exists and is not a regular file; remove it and retry", backup)
	}
	prev := filepath.Join(dir, "previous.old")
	if err := os.Rename(backup, prev); err != nil {
		return "", fmt.Errorf("could not move the earlier backup %s aside: %w", backup, err)
	}
	return prev, nil
}

func copyFile(src, dst string) error {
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
	if err := errors.Join(cerr, out.Close()); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}
