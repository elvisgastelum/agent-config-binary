// Package selfupdate updates agi itself.
//
// Check detects how agi was installed and which release its channel follows.
// Only an install whose receipt says install.sh or install.ps1 wrote it is
// replaced by Run; Homebrew, AUR, Scoop and go install installs get their
// package manager's upgrade command instead, and an unknown install gets the
// install one-liner.
//
// Run never executes or installs a binary that internal/verify has not
// verified: it downloads the archive, checksums.txt and its Sigstore bundle
// into a temporary directory next to the binary, verifies the bundle and the
// archive checksum (failing closed on any error), extracts agi, smoke-tests it
// with --version, keeps the current binary as <agi>.old, renames the new one
// over it (on Windows through a staged <agi>.new and the launcher target file), smoke-tests it again and rolls back on any failure, then rewrites
// the receipt.
package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sigstore/sigstore-go/pkg/root"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/startup"
	"github.com/elvisgastelum/agent-config/internal/verify"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Options configures Check and Run. The zero value updates the running binary
// from GitHub Releases.
type Options struct {
	// Executable is the agi to update; empty means the running binary.
	Executable string
	// Current is the version of Executable; empty means version.Version.
	Current string
	// Channel switches the followed channel (ChannelStable or ChannelPre) and
	// is saved in the receipt; empty keeps the receipt's channel.
	Channel string
	// Force allows reinstalling the same version and installing an older one.
	Force bool
	// BaseURL replaces https://github.com and https://api.github.com; empty
	// means the EnvBaseURL environment variable, and GitHub when it is unset.
	BaseURL string
	// HTTPClient makes the requests; nil means a client with a 10 minute timeout.
	HTTPClient *http.Client
	// TrustedMaterial is the Sigstore trust root; nil means the public-good
	// root (verify.PublicGoodTrustedRoot), fetched through TUF.
	TrustedMaterial root.TrustedMaterial
	// GOOS and GOARCH pick the release archive; empty means this platform.
	GOOS, GOARCH string
	// Progress, when set, is called at the start of each step of Run.
	Progress func(Progress)
	// Env is the environment (EnvBaseURL, GOBIN, GOPATH, HOME); nil means
	// paths.FromOS().
	Env *paths.Paths
	// verifyChecksums replaces the Sigstore check of the checksums file; nil
	// (always, in agi) means Sigstore against TrustedMaterial. Only
	// WithChecksumVerifier sets it, and only under go test.
	verifyChecksums ChecksumVerifier

	// now replaces time.Now in tests.
	now func() time.Time
}

// Step is one stage of Run, reported through Options.Progress.
type Step string

// Steps of Run, in order.
const (
	StepDownload  Step = "download"
	StepVerify    Step = "verify"
	StepExtract   Step = "extract"
	StepSmokeTest Step = "smoke-test"
	StepSwap      Step = "swap"
	StepReceipt   Step = "receipt"
)

// Progress is one progress report of Run.
type Progress struct {
	Step Step
	// Detail is a short human-readable line, such as the asset being downloaded.
	Detail string
}

// Check is what Check found: the install, the channel and the target release.
type Check struct {
	// Install is the detected install of the binary.
	Install Install
	// Updatable is true when Run may replace the binary (a receipt install
	// whose target release resolved).
	Updatable bool
	// Reason says why the binary cannot be updated here when Updatable is
	// false; for a package-manager install it names the command to run.
	Reason string
	// Channel is the channel followed: ChannelStable or ChannelPre.
	Channel string
	// ChannelChanged is true when Options.Channel differs from the receipt.
	ChannelChanged bool
	// Current is the running version; Latest the newest release the channel
	// follows, from Repo, as the archive Asset.
	Current, Latest, Repo, Asset string
	// Available is true when Run would install Latest: it is newer than
	// Current, or Force allows the reinstall or downgrade.
	Available bool
	// Downgrade is true when Latest is older than Current.
	Downgrade bool
	// Force is Options.Force, kept for Summary.
	Force bool
	// Warning is set when releases come from the EnvBaseURL test override.
	Warning string
}

// PackageManaged reports whether a package manager owns the binary, so the
// update is its upgrade command (Install.UpgradeCommand) rather than Run.
func (c Check) PackageManaged() bool { return c.Install.Manager() != "" }

// NeedsRun reports whether Run has something to do: install Latest or save a
// channel switch in the receipt.
func (c Check) NeedsRun() bool { return c.Updatable && (c.Available || c.ChannelChanged) }

// Summary is the one-line status for the user.
func (c Check) Summary() string {
	switch {
	case c.PackageManaged():
		return fmt.Sprintf("agi was installed with %s; update it with: %s", c.Install.Manager(), c.Install.UpgradeCommand())
	case !c.Updatable:
		return "cannot update: " + c.Reason
	case c.Available && c.Downgrade:
		return fmt.Sprintf("downgrade available: v%s -> v%s (%s, %s)", c.Current, c.Latest, c.Channel, c.Repo)
	case c.Available && c.Latest == c.Current:
		return fmt.Sprintf("reinstall: v%s (%s, %s)", c.Current, c.Channel, c.Repo)
	case c.Available:
		return fmt.Sprintf("update available: v%s -> v%s (%s, %s)", c.Current, c.Latest, c.Channel, c.Repo)
	case c.Downgrade:
		return fmt.Sprintf("up to date: v%s (%s); the newest %s release v%s is older, pass --force to install it", c.Current, c.Channel, c.Channel, c.Latest)
	}
	return fmt.Sprintf("up to date: v%s (%s)", c.Current, c.Channel)
}

func (o Options) goos() string {
	if o.GOOS != "" {
		return o.GOOS
	}
	return runtime.GOOS
}

func (o Options) goarch() string {
	if o.GOARCH != "" {
		return o.GOARCH
	}
	return runtime.GOARCH
}

func (o Options) current() string {
	if o.Current != "" {
		return o.Current
	}
	return version.Version
}

func (o Options) source() (*source, error) {
	base := o.BaseURL
	if base == "" {
		base = o.env().Var(EnvBaseURL)
	}
	return newSource(base, o.HTTPClient)
}

func (o Options) env() paths.Paths {
	if o.Env != nil {
		return *o.Env
	}
	return paths.FromOS()
}

func (o Options) timeNow() time.Time {
	if o.now != nil {
		return o.now()
	}
	return time.Now()
}

// CheckForUpdate detects the install and, for a receipt install, resolves the
// release its channel follows. It changes nothing. Failures (no network, no
// release, a bad receipt) come back as a Check with Updatable false and a
// Reason.
func CheckForUpdate(ctx context.Context, o Options) Check {
	in := Detect(o.Executable, o.env())
	c := Check{Install: in, Current: o.current(), Force: o.Force}
	if o.Channel != "" && o.Channel != ChannelStable && o.Channel != ChannelPre {
		c.Reason = fmt.Sprintf("unknown channel %q", o.Channel)
		return c
	}
	if !in.SelfManaged() {
		if in.ReceiptErr != nil {
			c.Reason = fmt.Sprintf("the install receipt cannot be used (%v); reinstall with: %s", in.ReceiptErr, InstallCommand)
		} else if in.Method == MethodUnknown {
			c.Reason = fmt.Sprintf("no install receipt next to %s, so agi does not know how it was installed; reinstall with: %s", in.Executable, InstallCommand)
		} else {
			c.Reason = "installed with " + in.Manager()
		}
		return c
	}
	c.Channel = in.Receipt.Channel
	if o.Channel != "" && o.Channel != c.Channel {
		c.Channel, c.ChannelChanged = o.Channel, true
	}
	if _, err := version.Parse(c.Current); err != nil {
		c.Reason = fmt.Sprintf("the running version %q is not a release version", c.Current)
		return c
	}
	src, err := o.source()
	if err != nil {
		c.Reason = err.Error()
		return c
	}
	if src.web != githubWeb {
		c.Warning = fmt.Sprintf("%s is set; downloading from %s (test only)", EnvBaseURL, src.web)
	}
	latest, repo, err := src.resolve(ctx, c.Channel)
	if err != nil {
		c.Reason = err.Error()
		return c
	}
	c.Updatable = true
	c.Latest, c.Repo = latest, repo
	c.Asset = assetName(latest, o.goos(), o.goarch())
	c.Downgrade = version.IsNewer(c.Current, latest)
	c.Available = version.IsNewer(latest, c.Current) || (o.Force && (c.Downgrade || latest == c.Current))
	return c
}

// Result is what Run did.
type Result struct {
	// Updated is true when the binary was replaced by Version.
	Updated bool
	// Version is the installed version afterwards.
	Version string
	// Channel is the channel saved in the receipt.
	Channel string
	// Backup is the previous binary, kept for a manual rollback; empty when
	// nothing was replaced.
	Backup string
	// Message is one sentence for the user.
	Message string
	// Err is the failure, nil on success. On failure the previous binary and
	// receipt are in place unless Inconsistent is set.
	Err error
	// Inconsistent is set when a rollback itself failed.
	Inconsistent bool
	// Warning is a problem after a successful update that the user should know about; empty
	// when none.
	Warning string
}

// Run carries out c, the result of CheckForUpdate with the same Options:
// it installs c.Latest after verifying it, or only saves a channel switch.
func Run(ctx context.Context, c Check, o Options) Result {
	fail := func(err error) Result {
		return Result{
			Version: c.Current, Channel: c.Install.receiptChannel(), Err: err,
			Message: fmt.Sprintf("Update failed: %v; the previous version is still installed.", err),
		}
	}
	if !c.Updatable {
		return fail(errors.New(c.Reason))
	}
	in := c.Install
	if !c.Available {
		if !c.ChannelChanged {
			return Result{Version: c.Current, Channel: c.Channel, Message: c.Summary()}
		}
		r := *in.Receipt
		r.Channel = c.Channel
		if err := writeReceipt(in.ReceiptPath, r); err != nil {
			return fail(err)
		}
		msg := fmt.Sprintf("Now following the %s channel; v%s is up to date.", c.Channel, c.Current)
		if c.Downgrade {
			msg = fmt.Sprintf("Now following the %s channel; v%s is newer than its newest release v%s, pass --force to install that.", c.Channel, c.Current, c.Latest)
		}
		return Result{Version: c.Current, Channel: c.Channel, Message: msg}
	}
	res, err := install(ctx, c, o)
	if err != nil {
		res.Err = err
		res.Version, res.Channel = c.Current, in.receiptChannel()
		if res.Inconsistent {
			res.Message = fmt.Sprintf("Update failed: %v, and restoring the previous binary failed; reinstall with: %s", err, InstallCommand)
		} else {
			res.Message = fmt.Sprintf("Update failed: %v; the previous version is still installed.", err)
		}
		return res
	}
	return res
}

func (i Install) receiptChannel() string {
	if i.Receipt == nil {
		return ""
	}
	return i.Receipt.Channel
}

func (o Options) progress(step Step, detail string) {
	if o.Progress != nil {
		o.Progress(Progress{Step: step, Detail: detail})
	}
}

// install downloads, verifies, smoke-tests and swaps in c.Latest.
func install(ctx context.Context, c Check, o Options) (Result, error) {
	in := c.Install
	exe := in.Executable
	dir := filepath.Dir(exe)
	// Run is exported, so the Check may be hand-built: only a release version
	// and its own asset name may reach a path or URL.
	if sv, err := version.Parse(c.Latest); err != nil || sv.String() != c.Latest {
		return Result{}, fmt.Errorf("invalid release version %q", c.Latest)
	}
	if c.Asset != assetName(c.Latest, o.goos(), o.goarch()) {
		return Result{}, fmt.Errorf("unexpected release asset %q", c.Asset)
	}
	if in.Receipt == nil || in.ReceiptPath == "" {
		return Result{}, errors.New("no install receipt")
	}
	src, err := o.source()
	if err != nil {
		return Result{}, err
	}
	// The temporary directory sits next to the binary so the final rename
	// stays on one filesystem, and only this user can write to it.
	tmp, err := os.MkdirTemp(dir, ".agi-update-")
	if err != nil {
		return Result{}, fmt.Errorf("cannot write to %s: %w", dir, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	o.progress(StepDownload, fmt.Sprintf("downloading %s from %s", c.Asset, c.Repo))
	checksums, err := src.getBytes(ctx, src.downloadURL(c.Repo, c.Latest, verify.ChecksumsAsset), maxSmallAsset)
	if err != nil {
		return Result{}, fmt.Errorf("could not download %s: %w", verify.ChecksumsAsset, err)
	}
	bundle, err := src.getBytes(ctx, src.downloadURL(c.Repo, c.Latest, verify.BundleAsset), maxSmallAsset)
	if err != nil {
		return Result{}, fmt.Errorf("could not download %s: %w", verify.BundleAsset, err)
	}
	archive := filepath.Join(tmp, c.Asset)
	if err := src.getFile(ctx, src.downloadURL(c.Repo, c.Latest, c.Asset), archive, maxArchiveSize); err != nil {
		return Result{}, fmt.Errorf("could not download %s: %w", c.Asset, err)
	}

	o.progress(StepVerify, "verifying the signature and checksum of "+c.Asset)
	identity, err := identityFor(c.Repo)
	if err != nil {
		return Result{}, err
	}
	verifier := o.verifyChecksums
	if verifier == nil {
		verifier = o.sigstoreVerifier
	}
	vc, err := verifier(checksums, bundle, identity)
	if err != nil {
		return Result{}, fmt.Errorf("verification failed: %w", err)
	}
	if err := vc.VerifyFile(c.Asset, archive); err != nil {
		return Result{}, fmt.Errorf("verification failed: %w", err)
	}
	sum, err := fileSHA256(archive)
	if err != nil {
		return Result{}, err
	}

	o.progress(StepExtract, "extracting agi")
	newBin := filepath.Join(tmp, binaryName(o.goos()))
	if err := extractBinary(archive, binaryName(o.goos()), newBin); err != nil {
		return Result{}, err
	}

	o.progress(StepSmokeTest, "checking that the new agi runs")
	if err := smokeTest(ctx, newBin, c.Latest); err != nil {
		return Result{}, err
	}

	receipt := *in.Receipt
	receipt.Channel, receipt.Version, receipt.Repo, receipt.Asset = c.Channel, c.Latest, c.Repo, c.Asset
	receipt.SHA256, receipt.Signature = sum, SignatureSigstore
	receipt.InstalledAt = receiptTime(o.timeNow())
	staged, err := stageReceipt(in.ReceiptPath, receipt)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.Remove(staged) }()

	o.progress(StepSwap, "replacing "+exe)
	backup := exe + ".old"
	if runtime.GOOS == "windows" {
		// The lock comes first: it stops a second update from moving the backup too.
		release, err := acquireUpdateLock(osFS{}, exe+".updating", time.Now())
		if err != nil {
			return Result{}, err
		}
		defer release()
	}
	// A backup from an earlier update moves into tmp (removed with it on
	// success) and comes back if this update fails.
	prev, err := stashBackup(backup, tmp)
	if err != nil {
		return Result{}, err
	}
	unstash := func(cause error) error {
		if prev == "" {
			return cause
		}
		if err := os.Rename(prev, backup); err != nil {
			return fmt.Errorf("%w (restoring the earlier backup %s: %v)", cause, backup, err)
		}
		return cause
	}
	target := ""
	if runtime.GOOS == "windows" {
		target = resolveTarget(osFS{}, LauncherTargetPath(o.env()), exe, exe+".new", backup)
	}
	if err := swap(exe, newBin, backup, target); err != nil {
		return Result{}, unstash(err)
	}
	rollback := func(cause error) (Result, error) {
		if rerr := restore(exe, backup, target); rerr != nil {
			// backup still holds the previous binary; keep the earlier backup
			// out of tmp so its removal does not delete it.
			if prev != "" {
				kept := backup + ".earlier"
				if err := os.Rename(prev, kept); err == nil {
					rerr = fmt.Errorf("%v; the earlier backup is at %s", rerr, kept)
				}
			}
			return Result{Inconsistent: true}, fmt.Errorf("%w (rollback: %v; the previous binary is at %s)", cause, rerr, backup)
		}
		return Result{}, unstash(cause)
	}
	if err := smokeTest(ctx, exe, c.Latest); err != nil {
		return rollback(fmt.Errorf("the installed agi failed its check: %w", err))
	}

	o.progress(StepReceipt, "updating "+in.ReceiptPath)
	if err := os.Rename(staged, in.ReceiptPath); err != nil {
		return rollback(fmt.Errorf("could not write the install receipt %s: %w", in.ReceiptPath, err))
	}
	res := Result{
		Updated: true, Version: c.Latest, Channel: c.Channel, Backup: backup,
		Message: fmt.Sprintf("Updated to v%s (%s)", c.Latest, c.Channel),
	}
	// The new binary's content cannot be applied by this one: leave a marker so its first
	// start re-applies the configuration. A failure here never undoes the update.
	if _, err := startup.RequestReapply(o.env(), c.Current, c.Latest); err != nil {
		res.Warning = fmt.Sprintf("could not record the start-up re-apply: %v; run `agent-config install` to re-apply your configuration", err)
	}
	return res, nil
}

// identityFor is the only certificate identity accepted for repo's releases.
func identityFor(repo string) (string, error) {
	switch repo {
	case StableRepo:
		return verify.IdentityStable, nil
	case PreRepo:
		return verify.IdentityBinary, nil
	}
	return "", fmt.Errorf("unknown release repository %s", repo)
}

// FileVerifier checks an archive against verified checksums.
type FileVerifier interface {
	VerifyFile(assetName, path string) error
}

// ChecksumVerifier verifies the checksums file against its bundle for one
// identity; only the result may check archives.
type ChecksumVerifier func(checksums, bundle []byte, identity string) (FileVerifier, error)

// WithChecksumVerifier returns o with v replacing the Sigstore check of the
// checksums file, for tests (see selfupdatetest.WithTestVerifier). Outside a
// go test binary (testing.Testing() is false) it returns o unchanged, so agi
// itself can never skip the signature check.
func WithChecksumVerifier(o Options, v ChecksumVerifier) Options {
	return withChecksumVerifier(o, v, testing.Testing())
}

// withChecksumVerifier sets v on o only when underTest is true.
func withChecksumVerifier(o Options, v ChecksumVerifier, underTest bool) Options {
	if !underTest {
		return o
	}
	o.verifyChecksums = v
	return o
}

// sigstoreVerifier is the production verifier: internal/verify against the
// configured or public-good trust root, narrowed to one identity.
func (o Options) sigstoreVerifier(checksums, bundle []byte, identity string) (FileVerifier, error) {
	tm := o.TrustedMaterial
	if tm == nil {
		tr, err := verify.PublicGoodTrustedRoot("")
		if err != nil {
			return nil, err
		}
		tm = tr
	}
	vc, err := verify.VerifyChecksums(checksums, bundle, verify.Options{
		TrustedMaterial: tm,
		Identities:      []string{identity},
	})
	if err != nil {
		return nil, err
	}
	return vc, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// smokeTimeout bounds one --version run of a new binary.
const smokeTimeout = 30 * time.Second

// smokeTest runs bin --version and requires it to print want.
func smokeTest(ctx context.Context, bin, want string) error {
	ctx, cancel := context.WithTimeout(ctx, smokeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Stdin = nil
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("the downloaded agi does not run on this system: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != want {
		return fmt.Errorf("the downloaded agi reports version %q, expected %s", got, want)
	}
	return nil
}
