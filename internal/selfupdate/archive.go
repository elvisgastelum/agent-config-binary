package selfupdate

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// assetName is the release archive for goos/goarch (docs/release.md, "Release assets").
func assetName(ver, goos, goarch string) string {
	ext := ".tar.gz"
	if goos == "windows" {
		ext = ".zip"
	}
	return "agent-config_" + ver + "_" + goos + "_" + goarch + ext
}

// binaryName is the executable inside the archive.
func binaryName(goos string) string {
	if goos == "windows" {
		return "agi.exe"
	}
	return "agi"
}

// extractBinary copies the top-level regular file name out of the verified
// archive at archivePath into dst (created new, mode 0755).
func extractBinary(archivePath, name, dst string) error {
	if strings.HasSuffix(archivePath, ".zip") {
		return extractZip(archivePath, name, dst)
	}
	return extractTarGz(archivePath, name, dst)
}

func extractTarGz(archivePath, name, dst string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("could not read the archive: %w", err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the archive has no %s", name)
		}
		if err != nil {
			return fmt.Errorf("could not read the archive: %w", err)
		}
		if h.Name != name && h.Name != "./"+name {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return fmt.Errorf("%s in the archive is not a regular file", name)
		}
		return writeBinary(dst, tr)
	}
}

func extractZip(archivePath, name, dst string) error {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("could not read the archive: %w", err)
	}
	defer func() { _ = zr.Close() }()
	for _, zf := range zr.File {
		if zf.Name != name {
			continue
		}
		if !zf.Mode().IsRegular() {
			return fmt.Errorf("%s in the archive is not a regular file", name)
		}
		rc, err := zf.Open()
		if err != nil {
			return fmt.Errorf("could not read the archive: %w", err)
		}
		werr := writeBinary(dst, rc)
		return errors.Join(werr, rc.Close())
	}
	return fmt.Errorf("the archive has no %s", name)
}

func writeBinary(dst string, r io.Reader) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(r, maxBinarySize+1))
	cerr := out.Close()
	if err := errors.Join(err, cerr); err != nil {
		return fmt.Errorf("could not extract the binary: %w", err)
	}
	if n > maxBinarySize {
		return errors.New("the binary in the archive is too large")
	}
	// The umask may have narrowed the create mode.
	return os.Chmod(dst, 0o755)
}
