package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ReceiptName is the install receipt written next to agi (docs/install.md, "Receipt").
const ReceiptName = "agi.receipt.json"

// Receipt is the install receipt install.sh and install.ps1 write, and
// self-update rewrites after a swap or a channel switch.
type Receipt struct {
	Schema      int    `json:"schema"`
	Method      string `json:"method"`
	Channel     string `json:"channel"`
	Version     string `json:"version"`
	Repo        string `json:"repo"`
	Asset       string `json:"asset"`
	SHA256      string `json:"sha256"`
	Signature   string `json:"signature"`
	InstalledAt string `json:"installed_at"`
}

// SignatureSigstore is the receipt signature value for a release checked by
// internal/verify (Sigstore bundle and checksum, natively).
const SignatureSigstore = "sigstore"

// maxReceiptSize bounds the receipt read; a real one is a few hundred bytes.
const maxReceiptSize = 64 << 10

// ReadReceipt reads and checks the receipt at path. It fails on a missing,
// oversized or malformed file, an unknown schema or channel.
func ReadReceipt(path string) (Receipt, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return Receipt{}, err
	}
	if !st.Mode().IsRegular() {
		return Receipt{}, fmt.Errorf("%s is not a regular file", path)
	}
	if st.Size() > maxReceiptSize {
		return Receipt{}, fmt.Errorf("%s is too large to be a receipt", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Receipt{}, err
	}
	var r Receipt
	if err := json.Unmarshal(data, &r); err != nil {
		return Receipt{}, fmt.Errorf("%s: %w", path, err)
	}
	if r.Schema != 1 {
		return Receipt{}, fmt.Errorf("%s: unsupported receipt schema %d", path, r.Schema)
	}
	if r.Channel != ChannelStable && r.Channel != ChannelPre {
		return Receipt{}, fmt.Errorf("%s: unknown channel %q", path, r.Channel)
	}
	return r, nil
}

// marshal writes the receipt in install.sh's field order and layout.
func (r Receipt) marshal() []byte {
	var b strings.Builder
	field := func(k, v string, last bool) {
		q, _ := json.Marshal(v)
		b.WriteString("  " + strconv.Quote(k) + ": " + string(q))
		if !last {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("{\n")
	b.WriteString("  \"schema\": " + strconv.Itoa(r.Schema) + ",\n")
	field("method", r.Method, false)
	field("channel", r.Channel, false)
	field("version", r.Version, false)
	field("repo", r.Repo, false)
	field("asset", r.Asset, false)
	field("sha256", r.SHA256, false)
	field("signature", r.Signature, false)
	field("installed_at", r.InstalledAt, true)
	b.WriteString("}\n")
	return []byte(b.String())
}

// stageReceipt writes r to a temporary file next to path and returns its
// name; commitReceipt renames it over path.
func stageReceipt(path string, r Receipt) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+ReceiptName+".update-*")
	if err != nil {
		return "", fmt.Errorf("could not write the install receipt: %w", err)
	}
	name := f.Name()
	_, werr := f.Write(r.marshal())
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("could not write the install receipt: %w", err)
	}
	if err := os.Chmod(name, 0o644); err != nil {
		_ = os.Remove(name)
		return "", fmt.Errorf("could not write the install receipt: %w", err)
	}
	return name, nil
}

// writeReceipt replaces the receipt at path atomically.
func writeReceipt(path string, r Receipt) error {
	staged, err := stageReceipt(path, r)
	if err != nil {
		return err
	}
	if err := os.Rename(staged, path); err != nil {
		_ = os.Remove(staged)
		return fmt.Errorf("could not write the install receipt %s: %w", path, err)
	}
	return nil
}

// receiptTime formats t as install.sh does.
func receiptTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }
