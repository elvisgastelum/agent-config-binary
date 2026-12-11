package selfupdate

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/sigstore/sigstore-go/pkg/testing/ca"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/startup"
	"github.com/elvisgastelum/agent-config/internal/verify"
)

func spec(ver string) *relSpec { return &relSpec{version: ver} }

func TestStableHappyPath(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.31.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	var steps []Step
	o := in.options(url)
	o.Progress = func(p Progress) { steps = append(steps, p.Step) }

	c := CheckForUpdate(context.Background(), o)
	if !c.Updatable || !c.Available || c.Latest != "0.31.0" || c.Repo != StableRepo {
		t.Fatalf("check = %+v", c)
	}
	if !strings.Contains(c.Warning, EnvBaseURL) {
		t.Fatalf("warning = %q", c.Warning)
	}
	if want := "update available: v0.30.0 -> v0.31.0 (stable, elvisgastelum/agent-config)"; c.Summary() != want {
		t.Fatalf("summary = %q", c.Summary())
	}
	res := Run(context.Background(), c, o)
	if res.Err != nil || !res.Updated || res.Warning != "" {
		t.Fatalf("run = %+v", res)
	}
	out, err := exec.Command(in.exe, "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "0.31.0" {
		t.Fatalf("new agi prints %q, %v", out, err)
	}
	if got := readFile(t, in.exe+".old"); got != oldBinary {
		t.Fatalf("agi.old = %q", got)
	}
	r, err := ReadReceipt(in.receipt)
	if err != nil {
		t.Fatal(err)
	}
	wantAsset := assetName("0.31.0", runtime.GOOS, runtime.GOARCH)
	if r.Version != "0.31.0" || r.Channel != ChannelStable || r.Repo != StableRepo || r.Asset != wantAsset ||
		r.Signature != "sigstore" || r.Method != "install.sh" || r.Schema != 1 {
		t.Fatalf("receipt = %+v", r)
	}
	assertNoTempDir(t, in.dir)
	wantSteps := []Step{StepDownload, StepVerify, StepExtract, StepSmokeTest, StepSwap, StepReceipt}
	if !reflect.DeepEqual(steps, wantSteps) {
		t.Fatalf("steps = %v", steps)
	}
}

func TestStableReceiptSHAIsArchiveSHA(t *testing.T) {
	skipWindows(t)
	r := writeRelease(t, relSpec{version: "0.31.0"}, StableRepo)
	url := serveReleases(t, &r, nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	c := CheckForUpdate(context.Background(), o)
	res := Run(context.Background(), c, o)
	if res.Err != nil {
		t.Fatal(res.Err)
	}
	rec, err := ReadReceipt(in.receipt)
	if err != nil {
		t.Fatal(err)
	}
	if rec.SHA256 != r.archiveSHA {
		t.Fatalf("receipt sha = %s, archive sha = %s", rec.SHA256, r.archiveSHA)
	}
}

func TestPreChannel(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.30.0"), spec("0.31.0-alpha.1"))
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	o.Channel = ChannelPre
	c := CheckForUpdate(context.Background(), o)
	if !c.Updatable || !c.ChannelChanged || !c.Available || c.Latest != "0.31.0-alpha.1" || c.Repo != LegacyPreRepo {
		t.Fatalf("check = %+v", c)
	}
	res := Run(context.Background(), c, o)
	if res.Err != nil || !res.Updated {
		t.Fatalf("run = %+v", res)
	}
	r, err := ReadReceipt(in.receipt)
	if err != nil {
		t.Fatal(err)
	}
	if r.Channel != ChannelPre || r.Repo != LegacyPreRepo || r.Version != "0.31.0-alpha.1" {
		t.Fatalf("receipt = %+v", r)
	}
	out, _ := exec.Command(in.exe, "--version").Output()
	if strings.TrimSpace(string(out)) != "0.31.0-alpha.1" {
		t.Fatalf("agi prints %q", out)
	}
}

func TestPreChannelPrefersNewerStable(t *testing.T) {
	url := newWorld(t, spec("0.31.0"), spec("0.31.0-alpha.1"))
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	o.Channel = ChannelPre
	c := CheckForUpdate(context.Background(), o)
	if !c.Updatable || c.Latest != "0.31.0" || c.Repo != StableRepo {
		t.Fatalf("check = %+v", c)
	}
}

func TestStableNeverTakesPrerelease(t *testing.T) {
	url := newWorld(t, spec("0.30.0"), spec("0.31.0-alpha.1"))
	in := newInstall(t, "0.30.0", ChannelStable)
	c := CheckForUpdate(context.Background(), in.options(url))
	if !c.Updatable || c.Available || c.Latest != "0.30.0" {
		t.Fatalf("check = %+v", c)
	}
	if want := "up to date: v0.30.0 (stable)"; c.Summary() != want {
		t.Fatalf("summary = %q", c.Summary())
	}
}

func TestNoStableRelease(t *testing.T) {
	url := newWorld(t, nil, spec("0.31.0-alpha.1"))
	in := newInstall(t, "0.30.0", ChannelStable)
	before := snapshot(t, in.dir)
	c := CheckForUpdate(context.Background(), in.options(url))
	if c.Updatable || !strings.Contains(c.Reason, "no stable agi release exists yet") || !strings.Contains(c.Reason, "--pre") {
		t.Fatalf("check = %+v", c)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

func TestUpToDate(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.30.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	before := snapshot(t, in.dir)
	o := in.options(url)
	c := CheckForUpdate(context.Background(), o)
	if c.Available || c.NeedsRun() || !c.Updatable {
		t.Fatalf("check = %+v", c)
	}
	res := Run(context.Background(), c, o)
	if res.Err != nil || res.Updated {
		t.Fatalf("run = %+v", res)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

func TestChannelSwitchOnly(t *testing.T) {
	url := newWorld(t, spec("0.30.0"), nil)
	in := newInstall(t, "0.30.0", ChannelPre)
	o := in.options(url)
	o.Channel = ChannelStable
	c := CheckForUpdate(context.Background(), o)
	if !c.NeedsRun() || c.Available || !c.ChannelChanged {
		t.Fatalf("check = %+v", c)
	}
	res := Run(context.Background(), c, o)
	if res.Err != nil || res.Updated {
		t.Fatalf("run = %+v", res)
	}
	r, err := ReadReceipt(in.receipt)
	if err != nil {
		t.Fatal(err)
	}
	want := in.rec
	want.Channel = ChannelStable
	if r != want {
		t.Fatalf("receipt = %+v, want %+v", r, want)
	}
	if got := readFile(t, in.exe); got != oldBinary {
		t.Fatalf("agi = %q", got)
	}
	if _, err := os.Lstat(in.exe + ".old"); !os.IsNotExist(err) {
		t.Fatalf("agi.old exists: %v", err)
	}
	assertNoTempDir(t, in.dir)
}

func TestDowngrade(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.31.0"), nil)
	in := newInstall(t, "0.32.0", ChannelStable)
	o := in.options(url)
	c := CheckForUpdate(context.Background(), o)
	if !c.Downgrade || c.Available || !strings.Contains(c.Summary(), "--force") {
		t.Fatalf("check = %+v, summary %q", c, c.Summary())
	}
	o.Force = true
	c = CheckForUpdate(context.Background(), o)
	if !c.Downgrade || !c.Available {
		t.Fatalf("forced check = %+v", c)
	}
	res := Run(context.Background(), c, o)
	if res.Err != nil || !res.Updated || res.Version != "0.31.0" {
		t.Fatalf("run = %+v", res)
	}
	r, _ := ReadReceipt(in.receipt)
	if r.Version != "0.31.0" {
		t.Fatalf("receipt = %+v", r)
	}
}

func TestTamperedReleaseIsRejected(t *testing.T) {
	skipWindows(t)
	for name, tp := range map[string]tamper{
		"archive": tamperArchive, "checksums": tamperChecksums, "bundle": tamperBundle, "identity": tamperIdentity,
	} {
		t.Run(name, func(t *testing.T) {
			url := newWorld(t, &relSpec{version: "0.31.0", tamper: tp}, nil)
			in := newInstall(t, "0.30.0", ChannelStable)
			before := snapshot(t, in.dir)
			o := in.options(url)
			c := CheckForUpdate(context.Background(), o)
			res := Run(context.Background(), c, o)
			if res.Err == nil || res.Updated || !strings.Contains(res.Message, "previous version is still installed") {
				t.Fatalf("run = %+v", res)
			}
			sameSnapshot(t, before, snapshot(t, in.dir))
			if got := readFile(t, in.exe); got != oldBinary {
				t.Fatalf("agi = %q", got)
			}
			if _, err := os.Lstat(in.exe + ".old"); !os.IsNotExist(err) {
				t.Fatalf("agi.old exists: %v", err)
			}
			assertNoTempDir(t, in.dir)
		})
	}
}

func TestRealVerifierFailsClosed(t *testing.T) {
	skipWindows(t)
	vs, err := ca.NewVirtualSigstore()
	if err != nil {
		t.Fatal(err)
	}
	url := newWorld(t, spec("0.31.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	before := snapshot(t, in.dir)
	o := in.options(url)
	o.verifyChecksums = nil
	o.TrustedMaterial = vs
	c := CheckForUpdate(context.Background(), o)
	res := Run(context.Background(), c, o)
	if res.Err == nil || res.Updated {
		t.Fatalf("run = %+v", res)
	}
	sentinels := []error{
		verify.ErrInvalidBundle, verify.ErrMissingBundle, verify.ErrSignature, verify.ErrIdentityNotAllowed,
		verify.ErrMalformedChecksums,
	}
	found := false
	for _, s := range sentinels {
		if errors.Is(res.Err, s) {
			found = true
		}
	}
	if !found {
		t.Fatalf("error is not a verify sentinel: %v", res.Err)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

func TestSmokeTestFailure(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, &relSpec{version: "0.31.0", script: "#!/bin/sh\necho 9.9.9\n"}, nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	before := snapshot(t, in.dir)
	o := in.options(url)
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err == nil || res.Updated {
		t.Fatalf("run = %+v", res)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

func TestRollbackAfterSwap(t *testing.T) {
	skipWindows(t)
	script := "#!/bin/sh\ncase \"$0\" in *.agi-update-*) echo 0.31.0;; *) exit 1;; esac\n"
	url := newWorld(t, &relSpec{version: "0.31.0", script: script}, nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	before := snapshot(t, in.dir)
	o := in.options(url)
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err == nil || res.Updated || res.Inconsistent {
		t.Fatalf("run = %+v", res)
	}
	if got := readFile(t, in.exe); got != oldBinary {
		t.Fatalf("agi = %q", got)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

func TestMethodFromPath(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	tests := []struct {
		exe  string
		env  map[string]string
		want Method
	}{
		{"/opt/homebrew/Cellar/agent-config/0.31.0/bin/agi", nil, MethodHomebrew},
		{"/home/linuxbrew/.linuxbrew/bin/agi", nil, MethodHomebrew},
		{"/opt/homebrew/bin/agi", nil, MethodHomebrew},
		{`C:/Users/x/scoop/apps/agent-config/current/agi.exe`, nil, MethodScoop},
		{"/home/u/gobin/agi", map[string]string{"GOBIN": "/home/u/gobin"}, MethodGoInstall},
		{"/home/u/gp/bin/agi", map[string]string{"GOPATH": "/home/u/gp"}, MethodGoInstall},
		{"/usr/local/bin/agi", map[string]string{"GOBIN": "/home/u/gobin", "GOPATH": "/home/u/gp"}, MethodUnknown},
	}
	for _, tc := range tests {
		if got := methodFromPath(filepath.FromSlash(tc.exe), env(tc.env)); got != tc.want {
			t.Errorf("methodFromPath(%q) = %s, want %s", tc.exe, got, tc.want)
		}
	}
}

func TestPackageManagedInstall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Cellar", "agent-config", "1", "bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "agi")
	if err := os.WriteFile(exe, []byte(oldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	before := snapshot(t, root)
	c := CheckForUpdate(context.Background(), Options{Executable: exe, Current: "0.30.0", BaseURL: "http://127.0.0.1:1"})
	if !c.PackageManaged() || c.Updatable || !strings.Contains(c.Summary(), "brew upgrade --cask elvisgastelum/tap/agent-config") {
		t.Fatalf("check = %+v, summary %q", c, c.Summary())
	}
	res := Run(context.Background(), c, Options{Executable: exe})
	if res.Err == nil || res.Updated {
		t.Fatalf("run = %+v", res)
	}
	sameSnapshot(t, before, snapshot(t, root))
}

func TestUnknownInstall(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agi")
	if err := os.WriteFile(exe, []byte(oldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	c := CheckForUpdate(context.Background(), Options{Executable: exe, Current: "0.30.0"})
	if c.Updatable || !strings.Contains(c.Reason, "no install receipt") {
		t.Fatalf("check = %+v", c)
	}
}

func TestDetectIgnoresForeignReceipts(t *testing.T) {
	for name, r := range map[string]Receipt{
		"homebrew method": {Schema: 1, Method: "homebrew", Channel: ChannelStable},
		"schema 2":        {Schema: 2, Method: "install.sh", Channel: ChannelStable},
	} {
		t.Run(name, func(t *testing.T) {
			in := newInstall(t, "0.30.0", ChannelStable)
			if err := os.WriteFile(in.receipt, r.marshal(), 0o644); err != nil {
				t.Fatal(err)
			}
			got := Detect(in.exe, paths.FromOS())
			if got.Method != MethodUnknown || got.Receipt != nil || got.SelfManaged() {
				t.Fatalf("detect = %+v", got)
			}
		})
	}
}

func TestNewSource(t *testing.T) {
	for _, base := range []string{"http://example.com:80", "ftp://x", "http://127.0.0.1", "https://exa mple.com"} {
		if _, err := newSource(base, nil); err == nil {
			t.Errorf("newSource(%q) succeeded", base)
		}
	}
	for _, base := range []string{"https://example.com", "http://127.0.0.1:1234", "http://localhost:80/", ""} {
		if _, err := newSource(base, nil); err != nil {
			t.Errorf("newSource(%q): %v", base, err)
		}
	}
}

func TestReceiptRoundTrip(t *testing.T) {
	want := Receipt{
		Schema: 1, Method: "install.sh", Channel: ChannelPre, Version: "0.31.0-alpha.1", Repo: LegacyPreRepo,
		Asset: "agent-config_0.31.0-alpha.1_linux_amd64.tar.gz", SHA256: strings.Repeat("cd", 32),
		Signature: SignatureSigstore, InstalledAt: "2026-02-03T04:05:06Z",
	}
	data := want.marshal()
	path := filepath.Join(t.TempDir(), ReceiptName)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadReceipt(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	last := -1
	for _, k := range []string{"schema", "method", "channel", "version", "repo", "asset", "sha256", "signature", "installed_at"} {
		i := strings.Index(string(data), `"`+k+`"`)
		if i <= last {
			t.Fatalf("field %s out of order in:\n%s", k, data)
		}
		last = i
	}
}

func assertNoTempDir(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".agi-update-") || strings.Contains(e.Name(), ".update-") {
			t.Fatalf("leftover %s", e.Name())
		}
	}
}

// A backup left by an earlier update survives a failed update.
func TestRollbackKeepsEarlierBackup(t *testing.T) {
	skipWindows(t)
	script := "#!/bin/sh\ncase \"$0\" in *.agi-update-*) echo 0.31.0;; *) exit 1;; esac\n"
	url := newWorld(t, &relSpec{version: "0.31.0", script: script}, nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	if err := os.WriteFile(in.exe+".old", []byte("earlier-backup\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, in.dir)
	o := in.options(url)
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err == nil || res.Updated || res.Inconsistent {
		t.Fatalf("run = %+v", res)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

// Run checks a hand-built Check: the asset must be the release's own archive name.
func TestRunRejectsForeignAsset(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, &relSpec{version: "0.31.0"}, nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	before := snapshot(t, in.dir)
	o := in.options(url)
	c := CheckForUpdate(context.Background(), o)
	for _, mutate := range []func(*Check){
		func(c *Check) { c.Asset = "../escape.tar.gz" },
		func(c *Check) { c.Latest = "0.31.0/../x" },
	} {
		bad := c
		mutate(&bad)
		if res := Run(context.Background(), bad, o); res.Err == nil || res.Updated {
			t.Fatalf("run = %+v", res)
		}
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
}

// A receipt that exists but cannot be used is named in the reason.
func TestBadReceiptReason(t *testing.T) {
	in := newInstall(t, "0.30.0", ChannelStable)
	if err := os.WriteFile(filepath.Join(in.dir, ReceiptName), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := CheckForUpdate(context.Background(), in.options("https://example.invalid"))
	if c.Updatable || !strings.Contains(c.Reason, "install receipt cannot be used") {
		t.Fatalf("check = %+v", c)
	}
}

// Switching to a channel whose newest release is older keeps the binary and names --force.
func TestChannelSwitchToOlderChannel(t *testing.T) {
	url := newWorld(t, spec("0.30.0"), spec("0.31.0-alpha.1"))
	in := newInstall(t, "0.31.0-alpha.1", ChannelPre)
	o := in.options(url)
	o.Channel = ChannelStable
	c := CheckForUpdate(context.Background(), o)
	if !c.NeedsRun() || c.Available || !c.Downgrade {
		t.Fatalf("check = %+v", c)
	}
	res := Run(context.Background(), c, o)
	if res.Err != nil || res.Updated || !strings.Contains(res.Message, "--force") {
		t.Fatalf("run = %+v", res)
	}
	if got := readFile(t, in.exe); got != oldBinary {
		t.Fatalf("agi = %q", got)
	}
}

func TestIdentityFor(t *testing.T) {
	for repo, want := range map[string]string{Repo: verify.IdentityStable, LegacyPreRepo: verify.IdentityBinary} {
		if got, err := identityFor(repo); err != nil || got != want {
			t.Errorf("identityFor(%s) = %q, %v", repo, got, err)
		}
	}
	if _, err := identityFor("someone/else"); err == nil {
		t.Error("identityFor accepted an unknown repository")
	}
}

func TestNoWarningWithoutOverride(t *testing.T) {
	env := paths.New(map[string]string{}, paths.Posix(), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	o := Options{Executable: in.exe, Current: "0.30.0", Env: &env,
		HTTPClient: &http.Client{Transport: failTransport{}}}
	if c := CheckForUpdate(context.Background(), o); c.Warning != "" {
		t.Fatalf("warning = %q", c.Warning)
	}
}

type failTransport struct{}

func (failTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline")
}

// seedManifest saves a Go-era manifest (one record stamped ver) in the fake state folder.
func seedManifest(t *testing.T, env paths.Paths, ver string) {
	t.Helper()
	m := &manifest.Manifest{Records: []*manifest.Record{
		{Kind: manifest.KindFile, Runtime: "claude", Component: "c", Path: "/p", Label: "l", Version: &ver},
	}}
	if err := manifest.Save(env.StatePaths().Manifest, m); err != nil {
		t.Fatal(err)
	}
}

func TestUpdateRequestsStartupReapply(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.31.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	seedManifest(t, *o.Env, "0.30.0")
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err != nil || !res.Updated || res.Warning != "" {
		t.Fatalf("run = %+v", res)
	}
	if got := readFile(t, startup.MarkerPath(*o.Env)); got != `{"format":1,"version":"0.30.0"}`+"\n" {
		t.Fatalf("marker = %q", got)
	}
}

func TestUpdateWarnsWhenMarkerCannotBeWritten(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.31.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	seedManifest(t, *o.Env, "0.30.0")
	if err := os.Mkdir(startup.MarkerPath(*o.Env), 0o755); err != nil {
		t.Fatal(err)
	}
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err != nil || !res.Updated {
		t.Fatalf("run = %+v", res)
	}
	if !strings.Contains(res.Warning, "could not record the start-up re-apply") {
		t.Fatalf("warning = %q", res.Warning)
	}
	out, err := exec.Command(in.exe, "--version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "0.31.0" {
		t.Fatalf("new agi prints %q, %v", out, err)
	}
	r, err := ReadReceipt(in.receipt)
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "0.31.0" {
		t.Fatalf("receipt = %+v", r)
	}
}

func TestForcedSameVersionWritesNoMarker(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.30.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	o.Force = true
	seedManifest(t, *o.Env, "0.30.0")
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err != nil || !res.Updated {
		t.Fatalf("run = %+v", res)
	}
	if _, err := os.Stat(startup.MarkerPath(*o.Env)); !os.IsNotExist(err) {
		t.Fatalf("marker written: %v", err)
	}
}

func TestUpdateWithoutManifestWritesNoMarker(t *testing.T) {
	skipWindows(t)
	url := newWorld(t, spec("0.31.0"), nil)
	in := newInstall(t, "0.30.0", ChannelStable)
	o := in.options(url)
	res := Run(context.Background(), CheckForUpdate(context.Background(), o), o)
	if res.Err != nil || !res.Updated || res.Warning != "" {
		t.Fatalf("run = %+v", res)
	}
	if _, err := os.Stat(startup.MarkerPath(*o.Env)); !os.IsNotExist(err) {
		t.Fatalf("marker written: %v", err)
	}
}

// oldStyleInstall is a pre-channel install as install.sh wrote it before the
// cutover: receipt repo LegacyPreRepo, signature sigstore.
func oldStyleInstall(t *testing.T) installed {
	t.Helper()
	in := newInstall(t, "0.31.0-alpha.1", ChannelPre)
	in.rec.Repo, in.rec.Signature = LegacyPreRepo, SignatureSigstore
	if err := os.WriteFile(in.receipt, in.rec.marshal(), 0o644); err != nil {
		t.Fatal(err)
	}
	return in
}

// updatePre runs a pre-channel check and update and returns the check and the
// rewritten receipt.
func updatePre(t *testing.T, in installed, url string) (Check, Receipt) {
	t.Helper()
	o := in.options(url)
	o.Channel = ChannelPre
	c := CheckForUpdate(context.Background(), o)
	res := Run(context.Background(), c, o)
	if res.Err != nil || !res.Updated {
		t.Fatalf("check = %+v, run = %+v", c, res)
	}
	r, err := ReadReceipt(in.receipt)
	if err != nil {
		t.Fatal(err)
	}
	return c, r
}

func TestPreChannelFollowsRepo(t *testing.T) {
	skipWindows(t)
	pairs := append(world(t, Repo, "0.31.0", "0.32.0-alpha.1"), world(t, LegacyPreRepo, "0.31.0-alpha.9")...)
	url := serveWorld(t, pairs...)
	in := newInstall(t, "0.30.0", ChannelStable)
	c, r := updatePre(t, in, url)
	if c.Latest != "0.32.0-alpha.1" || c.Repo != Repo {
		t.Fatalf("check = %+v", c)
	}
	if r.Repo != Repo || r.Channel != ChannelPre || r.Version != "0.32.0-alpha.1" {
		t.Fatalf("receipt = %+v", r)
	}
	out, _ := exec.Command(in.exe, "--version").Output()
	if strings.TrimSpace(string(out)) != "0.32.0-alpha.1" {
		t.Fatalf("agi prints %q", out)
	}
}

func TestStableIgnoresPrereleaseAndLegacy(t *testing.T) {
	pairs := append(world(t, Repo, "0.31.0", "0.32.0-alpha.1"), world(t, LegacyPreRepo, "0.33.0-alpha.1")...)
	url := serveWorld(t, pairs...)
	in := newInstall(t, "0.30.0", ChannelStable)
	c := CheckForUpdate(context.Background(), in.options(url))
	if !c.Updatable || !c.Available || c.Latest != "0.31.0" || c.Repo != Repo {
		t.Fatalf("check = %+v", c)
	}
}

func TestOldStyleReceiptMovesToRepo(t *testing.T) {
	skipWindows(t)
	url := serveWorld(t, world(t, Repo, "0.31.0-alpha.2")...)
	in := oldStyleInstall(t)
	c, r := updatePre(t, in, url)
	if c.Latest != "0.31.0-alpha.2" || c.Repo != Repo {
		t.Fatalf("check = %+v", c)
	}
	if r.Repo != Repo || r.Channel != ChannelPre || r.Version != "0.31.0-alpha.2" {
		t.Fatalf("receipt = %+v", r)
	}
}

func TestOldStyleReceiptStaysOnLegacyWhenNewer(t *testing.T) {
	skipWindows(t)
	pairs := append(world(t, Repo, "0.30.0"), world(t, LegacyPreRepo, "0.31.0-alpha.2")...)
	url := serveWorld(t, pairs...)
	in := oldStyleInstall(t)
	c, r := updatePre(t, in, url)
	if c.Latest != "0.31.0-alpha.2" || c.Repo != LegacyPreRepo {
		t.Fatalf("check = %+v", c)
	}
	if r.Repo != LegacyPreRepo || r.Channel != ChannelPre || r.Version != "0.31.0-alpha.2" {
		t.Fatalf("receipt = %+v", r)
	}
}

func TestPreTieStaysOnRepo(t *testing.T) {
	skipWindows(t)
	pairs := append(world(t, Repo, "0.31.0-alpha.2"), world(t, LegacyPreRepo, "0.31.0-alpha.2")...)
	url := serveWorld(t, pairs...)
	in := oldStyleInstall(t)
	c, r := updatePre(t, in, url)
	if c.Repo != Repo || r.Repo != Repo {
		t.Fatalf("check = %+v, receipt = %+v", c, r)
	}
}

func TestRepoReleaseSignedByBinaryIdentityIsRejected(t *testing.T) {
	skipWindows(t)
	rel := writeRelease(t, relSpec{version: "0.31.0-alpha.2", tamper: tamperIdentity}, Repo)
	url := serveWorld(t, served{Repo, rel})
	in := oldStyleInstall(t)
	before := snapshot(t, in.dir)
	o := in.options(url)
	o.Channel = ChannelPre
	c := CheckForUpdate(context.Background(), o)
	if c.Repo != Repo || c.Latest != "0.31.0-alpha.2" {
		t.Fatalf("check = %+v", c)
	}
	res := Run(context.Background(), c, o)
	if res.Err == nil || res.Updated {
		t.Fatalf("run = %+v", res)
	}
	sameSnapshot(t, before, snapshot(t, in.dir))
	if got := readFile(t, in.exe); got != oldBinary {
		t.Fatalf("agi = %q", got)
	}
}
