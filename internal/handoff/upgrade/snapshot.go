package upgrade

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// entry is one path as it was before the run.
type entry struct {
	path    string
	existed bool
	// link is the symlink target when the path was a symlink.
	link   string
	isLink bool
	isDir  bool
	data   []byte
	mode   fs.FileMode
}

// snapshot holds every file finish-upgrade may touch, so a failed run can put them back.
type snapshot struct {
	entries []entry
	seen    map[string]bool
	// dirs are the ancestor directories of the snapshot paths that did not exist; a rollback
	// removes them again when they are empty.
	dirs []string
	// backupsDir and backups are the backup stamps that existed; a rollback removes new ones.
	backupsDir string
	backups    map[string]bool
}

func newSnapshot(backupsDir string) (*snapshot, error) {
	s := &snapshot{seen: map[string]bool{}, backupsDir: backupsDir, backups: map[string]bool{}}
	names, err := os.ReadDir(backupsDir)
	if errors.Is(err, fs.ErrNotExist) {
		// A run that backs a file up creates the directory: a rollback removes it again.
		if err := s.missingAncestors(filepath.Join(backupsDir, "-")); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	for _, n := range names {
		s.backups[n.Name()] = true
	}
	return s, nil
}

// add records path, and the file a symlink at path points to, as they are now.
func (s *snapshot) add(path string) error {
	if path == "" || s.seen[path] {
		return nil
	}
	s.seen[path] = true
	e := entry{path: path}
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := s.missingAncestors(path); err != nil {
			return err
		}
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		e.existed, e.isLink = true, true
		if e.link, err = os.Readlink(path); err != nil {
			return err
		}
		// Writes follow the link, so the file it points to is what changes.
		if real, err := filepath.EvalSymlinks(path); err == nil {
			if err := s.add(real); err != nil {
				return err
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	case info.IsDir():
		e.existed, e.isDir = true, true
	case info.Mode().IsRegular():
		e.existed, e.mode = true, info.Mode().Perm()
		if e.data, err = os.ReadFile(path); err != nil {
			return err
		}
	default:
		return errors.New(path + " is not a regular file, a directory or a symlink")
	}
	s.entries = append(s.entries, e)
	return nil
}

// missingAncestors records the missing directories above path, deepest first. The first
// ancestor that exists ends the walk; when it is a symlink (a dangling one is replaced by a real
// directory when a file is written below it) the link is recorded so a rollback puts it back.
func (s *snapshot) missingAncestors(path string) error {
	for dir := filepath.Dir(path); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return s.add(dir)
			}
			return nil
		}
		if !slices.Contains(s.dirs, dir) {
			s.dirs = append(s.dirs, dir)
		}
	}
	return nil
}

// restore puts every recorded path back and removes what the run created. It keeps going
// after a failure and returns every error. Order: files that existed get their content back,
// files the run created go, then the backups and directories it created, then symlinks are put
// back (a directory written in place of a dangling link is gone by then).
func (s *snapshot) restore() error {
	var errs []error
	for _, e := range s.entries {
		if e.existed && !e.isLink && !e.isDir {
			errs = append(errs, restoreFile(e))
		}
	}
	for _, e := range s.entries {
		if !e.existed {
			errs = append(errs, removeCreated(e.path))
		}
	}
	if names, err := os.ReadDir(s.backupsDir); err == nil {
		for _, n := range names {
			if !s.backups[n.Name()] {
				errs = append(errs, os.RemoveAll(filepath.Join(s.backupsDir, n.Name())))
			}
		}
	}
	dirs := slices.Clone(s.dirs)
	// Deepest first: a longer path cannot be an ancestor of a shorter one.
	slices.SortFunc(dirs, func(a, b string) int { return len(b) - len(a) })
	for _, d := range dirs {
		errs = append(errs, removeCreated(d))
	}
	for _, e := range s.entries {
		switch {
		case e.isLink:
			errs = append(errs, restoreLink(e))
		case e.isDir:
			if err := os.MkdirAll(e.path, 0o755); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func restoreFile(e entry) error {
	info, err := os.Lstat(e.path)
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm() == e.mode {
		// Already as it was: a rollback writes nothing, so an unchanged file in a folder it cannot write is not an error.
		if data, err := os.ReadFile(e.path); err == nil && bytes.Equal(data, e.data) {
			return nil
		}
	}
	if err == nil && info.IsDir() {
		return errors.New("cannot restore " + e.path + ": it is now a directory")
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		if err := os.Remove(e.path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(e.path), 0o755); err != nil {
		return err
	}
	tmp := e.path + ".agent-config-restore"
	if err := os.WriteFile(tmp, e.data, e.mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, e.mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, e.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func restoreLink(e entry) error {
	if cur, err := os.Readlink(e.path); err == nil && cur == e.link {
		return nil
	}
	if info, err := os.Lstat(e.path); err == nil {
		if info.IsDir() {
			// A directory written where a dangling link was: put the link back once it is empty.
			if names, err := os.ReadDir(e.path); err != nil || len(names) > 0 {
				return errors.New("cannot restore the link " + e.path + ": it is now a directory that is not empty")
			}
		}
		if err := os.Remove(e.path); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(e.path), 0o755); err != nil {
		return err
	}
	return os.Symlink(e.link, e.path)
}

// removeCreated removes a path that did not exist before the run. A directory is removed only
// when empty: anything in it was not made by this run's tracked writes.
func removeCreated(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		names, err := os.ReadDir(path)
		if err != nil || len(names) > 0 {
			return err
		}
	}
	return os.Remove(path)
}
