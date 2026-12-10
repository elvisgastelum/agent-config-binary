//go:build windows

package ops

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unicode/utf16"
)

// retryFailedLinks keeps a record whose replaced link could not be put back in the manifest,
// so re-running uninstall retries it (docs/windows.md, symlinks).
const retryFailedLinks = true

const (
	fsctlSetReparsePoint                    = 0x000900A4
	ioReparseTagMountPoint                  = 0xA0000003
	symbolicLinkFlagDirectory               = 0x1
	symbolicLinkFlagAllowUnprivilegedCreate = 0x2
	maxReparseDataSize                      = 16 * 1024

	// errorPrivilegeNotHeld is ERROR_PRIVILEGE_NOT_HELD, what CreateSymbolicLink returns
	// without Developer Mode or administrator rights.
	errorPrivilegeNotHeld syscall.Errno = 1314
	errorInvalidParameter syscall.Errno = 87
)

// linkHint ends the error of a link that could not be made.
const linkHint = "enable Developer Mode or run as administrator"

// createSymlink makes a symbolic link, a directory link when dir is set (the target of a
// replaced link is gone, so it cannot be looked at to choose). Tests swap it to act as a
// runner without the symlink privilege.
var createSymlink = func(target, path string, dir bool) error {
	t, err := syscall.UTF16PtrFromString(filepath.FromSlash(target))
	if err != nil {
		return &os.LinkError{Op: "symlink", Old: target, New: path, Err: err}
	}
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return &os.LinkError{Op: "symlink", Old: target, New: path, Err: err}
	}
	var flags uint32
	if dir {
		flags |= symbolicLinkFlagDirectory
	}
	err = syscall.CreateSymbolicLink(p, t, flags|symbolicLinkFlagAllowUnprivilegedCreate)
	if errors.Is(err, errorInvalidParameter) {
		// Windows before 10 1703 rejects the unprivileged flag.
		err = syscall.CreateSymbolicLink(p, t, flags)
	}
	if err != nil {
		return &os.LinkError{Op: "symlink", Old: target, New: path, Err: err}
	}
	return nil
}

// restoreLink puts back a link that agent-config replaced. When the symbolic link cannot be
// made, a directory link whose target is an absolute path on a local volume comes back as a
// junction, which needs no privilege. Any other link fails with a hint and is never replaced
// by a copy.
func restoreLink(target, path string, dir bool) error {
	err := createSymlink(target, path, dir)
	if err == nil {
		return nil
	}
	if dir && isLocalAbs(target) {
		jerr := createJunction(target, path)
		if jerr == nil {
			return nil
		}
		return fmt.Errorf("%w (a junction failed too: %v); %s", err, jerr, linkHint)
	}
	return fmt.Errorf("%w; %s", err, linkHint)
}

// isLocalAbs reports an absolute path on a drive letter volume, such as C:\x. UNC, device
// and relative paths are not.
func isLocalAbs(p string) bool {
	return len(p) >= 3 && isDriveLetter(p[0]) && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

func isDriveLetter(c byte) bool { return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') }

// createJunction makes path a directory junction (mount point) to target. On failure the
// directory it made is removed.
func createJunction(target, path string) error {
	target = filepath.Clean(filepath.FromSlash(target))
	if !isLocalAbs(target) {
		return fmt.Errorf("junction target %s is not an absolute path on a local volume", target)
	}
	if err := os.Mkdir(path, 0o777); err != nil {
		return err
	}
	if err := setMountPoint(path, target); err != nil {
		_ = os.Remove(path)
		return &os.LinkError{Op: "junction", Old: target, New: path, Err: err}
	}
	return nil
}

// setMountPoint writes a mount point reparse point to the empty directory path.
func setMountPoint(path, target string) error {
	sub := utf16.Encode([]rune(`\??\` + target))
	prn := utf16.Encode([]rune(target))
	// REPARSE_DATA_BUFFER: tag, data length, reserved, then the MountPointReparseBuffer: the
	// substitute and print name offsets and lengths (bytes, no NUL), then both names, each
	// NUL-terminated.
	dataLen := 8 + (len(sub)+1+len(prn)+1)*2
	if 8+dataLen > maxReparseDataSize {
		return fmt.Errorf("junction target is too long: %s", target)
	}
	buf := make([]byte, 8+dataLen)
	le := binary.LittleEndian
	le.PutUint32(buf[0:], ioReparseTagMountPoint)
	le.PutUint16(buf[4:], uint16(dataLen))
	le.PutUint16(buf[8:], 0)
	le.PutUint16(buf[10:], uint16(len(sub)*2))
	le.PutUint16(buf[12:], uint16((len(sub)+1)*2))
	le.PutUint16(buf[14:], uint16(len(prn)*2))
	off := 16
	for _, c := range sub {
		le.PutUint16(buf[off:], c)
		off += 2
	}
	off += 2
	for _, c := range prn {
		le.PutUint16(buf[off:], c)
		off += 2
	}

	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OPEN_REPARSE_POINT|syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer func() { _ = syscall.CloseHandle(h) }()
	var n uint32
	return syscall.DeviceIoControl(h, fsctlSetReparsePoint, &buf[0], uint32(len(buf)), nil, 0, &n, nil)
}

// isLink reports whether fi (from Lstat of path) is a link: a symbolic link, or a junction,
// which Lstat reports as irregular.
func isLink(path string, fi fs.FileInfo) bool {
	if fi.Mode()&fs.ModeSymlink != 0 {
		return true
	}
	if fi.Mode()&fs.ModeIrregular == 0 {
		return false
	}
	_, err := os.Readlink(path)
	return err == nil
}
