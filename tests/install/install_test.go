package install_test

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

type receipt struct {
	Schema    int    `json:"schema"`
	Method    string `json:"method"`
	Channel   string `json:"channel"`
	Version   string `json:"version"`
	Repo      string `json:"repo"`
	Asset     string `json:"asset"`
	SHA256    string `json:"sha256"`
	Signature string `json:"signature"`
}

func (r *rig) receipt() receipt {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(r.binDir(), "agi.receipt.json"))
	if err != nil {
		r.t.Fatalf("read receipt: %v", err)
	}
	var rc receipt
	if err := json.Unmarshal(data, &rc); err != nil {
		r.t.Fatalf("receipt is not JSON: %v\n%s", err, data)
	}
	return rc
}

func parseJSON(t *testing.T, stdout string) map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(stdout))
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("stdout is not a JSON object: %v\n%s", err, stdout)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		t.Fatalf("stdout has more than one JSON value:\n%s", stdout)
	}
	return doc
}

func TestStableHappyPath(t *testing.T) {
	t.Parallel()
	d := buildDist(t, "0.30.0")
	r := newRig(t, serve(t, d, true).URL)

	res := r.run()
	r.assertOK(res)
	if res.stdout != "" {
		t.Errorf("stdout = %q, want empty", res.stdout)
	}
	if got := r.agiVersion(); got != "0.30.0" {
		t.Errorf("agi --version = %q", got)
	}
	r.assertAliases()
	rc := r.receipt()
	if rc.Schema != 1 || rc.Method != "install.sh" || rc.Channel != "stable" || rc.Version != "0.30.0" ||
		rc.Repo != repoStable || rc.Signature != "none" {
		t.Errorf("receipt = %+v", rc)
	}
	if rc.SHA256 != d.sha[rc.Asset] || rc.SHA256 == "" {
		t.Errorf("receipt sha256 %q, want %q", rc.SHA256, d.sha[rc.Asset])
	}
	for _, want := range []string{"only the SHA-256 checksum was verified", "is not on your PATH"} {
		if !strings.Contains(res.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, res.stderr)
		}
	}
}

func TestNoStableRelease(t *testing.T) {
	t.Parallel()
	r := newRig(t, servePreCutover(t, buildDist(t, "0.30.0-alpha.1")))
	r.assertFailed(r.run(), "--pre")
	r.assertNothingInstalled()
}

func TestPreJSON(t *testing.T) {
	t.Parallel()
	r := newRig(t, servePreCutover(t, buildDist(t, "0.30.0-alpha.1")))

	res := r.run("--pre", "--json")
	r.assertOK(res)
	doc := parseJSON(t, res.stdout)
	for k, want := range map[string]any{
		"ok": true, "action": "install", "channel": "pre", "version": "0.30.0-alpha.1",
		"repo": repoLegacyPre, "signature": "none",
	} {
		if doc[k] != want {
			t.Errorf("%s = %v, want %v", k, doc[k], want)
		}
	}
	if aliases, _ := doc["aliases"].([]any); len(aliases) != 2 {
		t.Errorf("aliases = %v, want 2 paths", doc["aliases"])
	}
	if got := r.agiVersion(); got != "0.30.0-alpha.1" {
		t.Errorf("agi --version = %q", got)
	}
}

func TestPreNewestAcrossRepos(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, stable, pre, wantVersion, wantRepo string
	}{
		{"stable is newer", "0.31.0", "0.31.0-beta.1", "0.31.0", repoStable},
		{"pre-release is newer", "0.30.0", "0.31.0-alpha.2", "0.31.0-alpha.2", repoLegacyPre},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			url := serveSplit(t, buildDist(t, tc.stable), buildDist(t, tc.pre), nil)
			r := newRig(t, url)
			r.assertOK(r.run("--pre"))
			if got := r.agiVersion(); got != tc.wantVersion {
				t.Errorf("agi --version = %q, want %q", got, tc.wantVersion)
			}
			rc := r.receipt()
			if rc.Channel != "pre" || rc.Repo != tc.wantRepo || rc.Version != tc.wantVersion {
				t.Errorf("receipt = %+v", rc)
			}
		})
	}
}

// TestPostCutoverRepos covers a pre-release landing on agent-config while the
// archived binary repo still lists its old pre-releases.
func TestPostCutoverRepos(t *testing.T) {
	t.Parallel()
	pre := func(v string) []repoRelease { return []repoRelease{{buildDist(t, v), false}} }
	cases := []struct {
		name        string
		args        []string
		agi, legacy []repoRelease
		wantVersion string
		wantRepo    string
		wantChannel string
	}{
		{"pre on agent-config is newer", []string{"--pre"}, pre("0.31.0-alpha.2"), pre("0.31.0-alpha.1"), "0.31.0-alpha.2", repoStable, "pre"},
		{"legacy pre is newer", []string{"--pre"}, pre("0.31.0-alpha.1"), pre("0.31.0-alpha.2"), "0.31.0-alpha.2", repoLegacyPre, "pre"},
		{"tie goes to agent-config", []string{"--pre"}, pre("0.31.0-alpha.1"), pre("0.31.0-alpha.1"), "0.31.0-alpha.1", repoStable, "pre"},
		{"pre only on agent-config", []string{"--pre"}, pre("0.31.0-alpha.1"), nil, "0.31.0-alpha.1", repoStable, "pre"},
		{"stable beats an older pre on agent-config", []string{"--pre"},
			append(pre("0.30.0-alpha.1"), repoRelease{buildDist(t, "0.30.0"), true}), nil, "0.30.0", repoStable, "pre"},
		{"stable channel ignores a newer pre", nil,
			append(pre("0.31.0-alpha.1"), repoRelease{buildDist(t, "0.30.0"), true}), pre("0.32.0-alpha.1"), "0.30.0", repoStable, "stable"},
		{"pinned pre only on agent-config", []string{"--version", "0.31.0-alpha.1"}, pre("0.31.0-alpha.1"), pre("0.30.0-alpha.1"), "0.31.0-alpha.1", repoStable, "pre"},
		{"pinned pre only on legacy", []string{"--version", "0.30.0-alpha.1"}, pre("0.31.0-alpha.1"), pre("0.30.0-alpha.1"), "0.30.0-alpha.1", repoLegacyPre, "pre"},
		{"pinned pre on both goes to agent-config", []string{"--version", "0.31.0-alpha.1"}, pre("0.31.0-alpha.1"), pre("0.31.0-alpha.1"), "0.31.0-alpha.1", repoStable, "pre"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			url := serveRepos(t, map[string][]repoRelease{repoStable: tc.agi, repoLegacyPre: tc.legacy}, nil)
			r := newRig(t, url)
			r.assertOK(r.run(tc.args...))
			if got := r.agiVersion(); got != tc.wantVersion {
				t.Errorf("agi --version = %q, want %q", got, tc.wantVersion)
			}
			rc := r.receipt()
			if rc.Channel != tc.wantChannel || rc.Repo != tc.wantRepo || rc.Version != tc.wantVersion {
				t.Errorf("receipt = %+v", rc)
			}
		})
	}
}

func TestTypeScriptTagsIgnored(t *testing.T) {
	t.Parallel()
	d := buildDist(t, "0.30.0")
	url := serveSplit(t, d, d, map[string]string{
		"/repos/" + repoStable + "/releases": `[{"tag_name":"v0.26.3","prerelease":false,"body":"x, \"tag_name\": \"v9.9.9\", y"}]`,
	})
	r := newRig(t, url)
	r.assertFailed(r.run(), "--pre")
	r.assertNothingInstalled()
}

func TestChecksumFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, want string
		mutate     func([]sumEntry) []sumEntry
	}{
		{"mismatch", "checksum mismatch", func(s []sumEntry) []sumEntry {
			for i := range s {
				s[i].hash = strings.Repeat("0", 64)
			}
			return s
		}},
		{"asset missing", "nothing was installed", func([]sumEntry) []sumEntry { return nil }},
		{"duplicate entry", "no single valid entry", func(s []sumEntry) []sumEntry { return append(s, s...) }},
		{"crlf line endings", "no single valid entry", func(s []sumEntry) []sumEntry {
			for i := range s {
				s[i].name += "\r"
			}
			return s
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, serve(t, buildDist(t, "0.30.0", tc.mutate), true).URL)
			r.assertFailed(r.run(), tc.want)
			r.assertNothingInstalled()
		})
	}
}

func TestSignatures(t *testing.T) {
	t.Parallel()
	t.Run("cosign fails", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.addCosign(1)
		r.assertFailed(r.run(), "signature verification")
		r.assertNothingInstalled()
	})
	t.Run("cosign passes", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.addCosign(0)
		r.assertOK(r.run())
		if sig := r.receipt().Signature; sig != "cosign" {
			t.Errorf("receipt signature = %q", sig)
		}
		log := r.cosignLog()
		for _, want := range []string{
			"--certificate-identity https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main",
			"--certificate-oidc-issuer https://token.actions.githubusercontent.com",
			"--bundle",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("cosign log lacks %q:\n%s", want, log)
			}
		}
	})
	t.Run("require signature without tools", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		res := r.run("--require-signature")
		r.assertFailed(res, "--require-signature")
		r.assertNothingInstalled()
	})
}

func TestUnsupportedPlatform(t *testing.T) {
	t.Parallel()
	cases := []struct{ os, arch, want string }{
		{"FreeBSD", "x86_64", "unsupported OS"},
		{"Linux", "riscv64", "unsupported architecture"},
	}
	for _, tc := range cases {
		t.Run(tc.os+"/"+tc.arch, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
			res := r.runEnv([]string{"FAKE_OS=" + tc.os, "FAKE_ARCH=" + tc.arch})
			r.assertFailed(res, tc.want)
			r.assertNothingInstalled()
		})
	}
	t.Run("Darwin/arm64 installs", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.assertOK(r.runEnv([]string{"FAKE_OS=Darwin", "FAKE_ARCH=arm64"}))
		if got := r.receipt().Asset; got != "agent-config_0.30.0_darwin_arm64.tar.gz" {
			t.Errorf("asset = %q", got)
		}
	})
}

func TestReplaceExisting(t *testing.T) {
	t.Parallel()
	r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
	r.assertOK(r.run())
	if got := r.agiVersion(); got != "0.30.0" {
		t.Fatalf("first install: %q", got)
	}

	r.url = serve(t, buildDist(t, "0.30.1"), true).URL
	for i := 0; i < 2; i++ {
		r.assertOK(r.run())
		if got := r.agiVersion(); got != "0.30.1" {
			t.Errorf("run %d: agi --version = %q", i, got)
		}
		if v := r.receipt().Version; v != "0.30.1" {
			t.Errorf("run %d: receipt version = %q", i, v)
		}
		r.assertAliases()
	}
}

func TestDryRun(t *testing.T) {
	t.Parallel()
	r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
	res := r.run("--dry-run", "--json")
	r.assertOK(res)
	doc := parseJSON(t, res.stdout)
	if doc["dry_run"] != true || doc["version"] != "0.30.0" {
		t.Errorf("doc = %v", doc)
	}
	if _, err := os.Stat(r.binDir()); !os.IsNotExist(err) {
		t.Errorf("bin dir exists after dry run (err %v)", err)
	}
}

func TestPins(t *testing.T) {
	t.Parallel()
	t.Run("AGI_VERSION pre-release", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, servePreCutover(t, buildDist(t, "0.30.0-alpha.1")))
		r.assertOK(r.runEnv([]string{"AGI_VERSION=0.30.0-alpha.1"}))
		if rc := r.receipt(); rc.Repo != repoLegacyPre || rc.Channel != "pre" {
			t.Errorf("receipt = %+v", rc)
		}
	})
	t.Run("--version stable", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.assertOK(r.run("--version", "0.30.0"))
		if rc := r.receipt(); rc.Repo != repoStable || rc.Version != "0.30.0" {
			t.Errorf("receipt = %+v", rc)
		}
	})
	for _, v := range []string{"0.26.0", "x;y"} {
		t.Run("rejects "+v, func(t *testing.T) {
			t.Parallel()
			r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
			res := r.run("--version", v)
			if res.code == 0 {
				t.Errorf("exit 0, want failure")
			}
			r.assertNothingInstalled()
		})
	}
}

func TestUninstall(t *testing.T) {
	t.Parallel()
	t.Run("after install", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.assertOK(r.run())
		res := r.run("--uninstall", "--json")
		r.assertOK(res)
		if doc := parseJSON(t, res.stdout); doc["action"] != "uninstall" || doc["ok"] != true {
			t.Errorf("doc = %v", doc)
		}
		r.assertNothingInstalled()
	})
	t.Run("without receipt", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		if err := os.MkdirAll(r.binDir(), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(r.binDir(), "agi"), []byte("not ours"), 0o755)
		res := r.run("--uninstall")
		r.assertFailed(res, "no install.sh receipt")
		if !r.installed("agi") {
			t.Errorf("agi was removed")
		}
	})
}

func TestForeignAliasKept(t *testing.T) {
	t.Parallel()
	r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
	if err := os.MkdirAll(r.binDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(r.binDir(), "agent-config")
	writeFile(t, foreign, []byte("ts wrapper"), 0o755)

	res := r.run()
	r.assertOK(res)
	if data, _ := os.ReadFile(foreign); string(data) != "ts wrapper" {
		t.Errorf("foreign alias changed: %q", data)
	}
	if !strings.Contains(res.stderr, "left it in place") {
		t.Errorf("stderr lacks warning:\n%s", res.stderr)
	}
	if target, err := os.Readlink(filepath.Join(r.binDir(), "model-ladder")); err != nil || target != "agi" {
		t.Errorf("model-ladder target %q (err %v)", target, err)
	}
}

func TestBaseURLGuard(t *testing.T) {
	t.Parallel()
	r := newRig(t, "http://example.com:80")
	if res := r.run(); res.code == 0 {
		t.Errorf("exit 0, want failure; stderr:\n%s", res.stderr)
	}
	r.assertNothingInstalled()
}

func TestSemverCmp(t *testing.T) {
	t.Parallel()
	requireTools(t)
	src, err := os.ReadFile(scriptPath(t))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(src), "\n"), "\n")
	if last := lines[len(lines)-1]; last != `main "$@"` {
		t.Fatalf("last line of install.sh = %q, want main \"$@\"", last)
	}
	lib := filepath.Join(t.TempDir(), "lib.sh")
	writeFile(t, lib, []byte(strings.Join(lines[:len(lines)-1], "\n")+"\n"), 0o644)

	cases := []struct{ a, b, want string }{
		{"0.30.0", "0.30.0-alpha.1", "1"},
		{"0.30.0-alpha.2", "0.30.0-alpha.10", "-1"},
		{"0.30.0-beta.1", "0.30.0-alpha.9", "1"},
		{"0.30.0-alpha", "0.30.0-alpha.1", "-1"},
		{"0.30.0-1", "0.30.0-alpha", "-1"},
		{"0.30.0-1e3", "0.30.0-2e0", "-1"},
		{"0.30.0-alpha.1", "0.30.0-0", "1"},
		{"0.30.0+x", "0.30.0", "0"},
		{"0.10.0", "0.9.0", "1"},
		{"1.0.0", "0.99.99", "1"},
	}
	for _, tc := range cases {
		t.Run(tc.a+" vs "+tc.b, func(t *testing.T) {
			t.Parallel()
			out, err := exec.Command("sh", "-c", `. "$1"; semver_cmp "$2" "$3"`, "sh", lib, tc.a, tc.b).Output()
			if err != nil {
				t.Fatalf("semver_cmp: %v", err)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("semver_cmp %s %s = %s, want %s", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestShellcheck(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no shell on windows")
	}
	path, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck not found on PATH")
	}
	out, err := exec.Command(path, "-s", "sh", scriptPath(t)).CombinedOutput()
	if err != nil {
		t.Errorf("shellcheck: %v\n%s", err, out)
	}
}

func TestChecksumBinaryMarker(t *testing.T) {
	t.Parallel()
	r := newRig(t, serve(t, buildDist(t, "0.30.0", func(s []sumEntry) []sumEntry {
		for i := range s {
			s[i].hash = strings.ToUpper(s[i].hash)
			s[i].name = "*" + s[i].name
		}
		return s
	}), true).URL)
	r.assertOK(r.run())
	if rc := r.receipt(); rc.SHA256 != strings.ToLower(rc.SHA256) || rc.SHA256 == "" {
		t.Errorf("receipt sha256 = %q", rc.SHA256)
	}
}

func TestOldCosignFallsBack(t *testing.T) {
	t.Parallel()
	r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
	r.addCosignVersion("v2.4.1", 0)
	res := r.run()
	r.assertOK(res)
	if !strings.Contains(res.stderr, "not v3 or later") {
		t.Errorf("stderr lacks cosign warning:\n%s", res.stderr)
	}
	if sig := r.receipt().Signature; sig != "none" {
		t.Errorf("receipt signature = %q, want none", sig)
	}
	if log := r.readLog(r.cosign); log != "" {
		t.Errorf("verify-blob was called:\n%s", log)
	}
}

func TestGhAttestation(t *testing.T) {
	t.Parallel()
	t.Run("signed in passes", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.addGh(0, 0)
		r.assertOK(r.run())
		if sig := r.receipt().Signature; sig != "gh" {
			t.Errorf("receipt signature = %q", sig)
		}
		log := r.readLog(r.ghLog)
		for _, want := range []string{
			"attestation verify",
			"--bundle",
			"--repo elvisgastelum/agent-config",
			"--cert-identity https://github.com/elvisgastelum/agent-config/.github/workflows/release.yml@refs/heads/main",
			"--cert-oidc-issuer https://token.actions.githubusercontent.com",
		} {
			if !strings.Contains(log, want) {
				t.Errorf("gh log lacks %q:\n%s", want, log)
			}
		}
	})
	t.Run("signed in fails", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.addGh(0, 1)
		r.assertFailed(r.run(), "attestation verification")
		r.assertNothingInstalled()
	})
	t.Run("not signed in", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.addGh(1, 0)
		res := r.run()
		r.assertOK(res)
		if !strings.Contains(res.stderr, "not signed in") {
			t.Errorf("stderr lacks warning:\n%s", res.stderr)
		}
		if sig := r.receipt().Signature; sig != "none" {
			t.Errorf("receipt signature = %q", sig)
		}
		if log := r.readLog(r.ghLog); log != "" {
			t.Errorf("attestation verify was called:\n%s", log)
		}
	})
	t.Run("not signed in with require-signature", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		r.addGh(1, 0)
		r.assertFailed(r.run("--require-signature"), "--require-signature")
		r.assertNothingInstalled()
	})
}

func TestWgetFetcher(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("wget"); err != nil {
		t.Skip("wget not found on PATH")
	}
	r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
	r.noCurl = true
	res := r.run()
	r.assertOK(res)
	if !strings.Contains(res.stderr, "wget cannot refuse a redirect") {
		t.Errorf("stderr lacks wget warning:\n%s", res.stderr)
	}
	if got := r.agiVersion(); got != "0.30.0" {
		t.Errorf("agi --version = %q", got)
	}
}

// proxyRig is a rig with AGI_RELEASE_BASE_URL unset whose curl reaches srv.
func proxyRig(t *testing.T, srv *releaseserver.Server) *rig {
	t.Helper()
	r := newRig(t, srv.URL)
	r.noBase = true
	r.addCurlProxy(srv.URL)
	return r
}

func isListing(path string) bool {
	return strings.Contains(path, "/repos/") && strings.HasSuffix(path, "/releases")
}

// assertAuth checks that every release listing request carries wantListing and
// every other request carries wantOther, and that both kinds were seen.
func assertAuth(t *testing.T, srv *releaseserver.Server, wantListing, wantOther string) {
	t.Helper()
	listings, others := 0, 0
	for _, req := range srv.Requests() {
		if isListing(req.Path) {
			listings++
			if req.Authorization != wantListing {
				t.Errorf("listing %s Authorization = %q, want %q", req.Path, req.Authorization, wantListing)
			}
			continue
		}
		others++
		if req.Authorization != wantOther {
			t.Errorf("request %s Authorization = %q, want %q", req.Path, req.Authorization, wantOther)
		}
	}
	if listings == 0 || others == 0 {
		t.Errorf("saw %d listing and %d other requests, want at least one of each: %+v", listings, others, srv.Requests())
	}
}

func assertNoToken(t *testing.T, res result, token string) {
	t.Helper()
	if strings.Contains(res.stdout+res.stderr, token) {
		t.Errorf("output contains the token:\n%s\n%s", res.stdout, res.stderr)
	}
}

func TestTokenSentOnlyToAPIListing(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := proxyRig(t, srv)
	res := r.runEnv([]string{"GH_TOKEN=ghp_testtoken123"})
	r.assertOK(res)
	assertAuth(t, srv, "Bearer ghp_testtoken123", "")
	assertNoToken(t, res, "ghp_testtoken123")
}

func TestGithubTokenFallback(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := proxyRig(t, srv)
	res := r.runEnv([]string{"GITHUB_TOKEN=ghp_fallback456"})
	r.assertOK(res)
	assertAuth(t, srv, "Bearer ghp_fallback456", "")
	assertNoToken(t, res, "ghp_fallback456")
}

func TestGhTokenWinsOverGithubToken(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := proxyRig(t, srv)
	res := r.runEnv([]string{"GH_TOKEN=ghp_first", "GITHUB_TOKEN=ghp_second"})
	r.assertOK(res)
	assertAuth(t, srv, "Bearer ghp_first", "")
	assertNoToken(t, res, "ghp_first")
	assertNoToken(t, res, "ghp_second")
}

func TestTokenWithBadCharactersIgnored(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := proxyRig(t, srv)
	res := r.runEnv([]string{"GH_TOKEN=ghp_bad\ntoken"})
	r.assertOK(res)
	if !strings.Contains(res.stderr, "GH_TOKEN/GITHUB_TOKEN has unexpected characters") {
		t.Errorf("stderr missing bad-character warning:\n%s", res.stderr)
	}
	assertAuth(t, srv, "", "")
	assertNoToken(t, res, "ghp_bad")
}

func TestNoTokenNoAuthorization(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := proxyRig(t, srv)
	r.assertOK(r.run())
	assertAuth(t, srv, "", "")
}

func TestTokenNotSentToReleaseBase(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := newRig(t, srv.URL)
	res := r.runEnv([]string{"GH_TOKEN=ghp_testtoken123"})
	r.assertOK(res)
	for _, req := range srv.Requests() {
		if req.Authorization != "" {
			t.Errorf("request %s carried Authorization %q", req.Path, req.Authorization)
		}
	}
	if len(srv.Requests()) == 0 {
		t.Error("server saw no requests")
	}
	assertNoToken(t, res, "ghp_testtoken123")
}

func TestRejectedTokenFallsBackAnonymously(t *testing.T) {
	t.Parallel()
	srv := releaseserver.StartT(t, releaseserver.Options{Dir: buildDist(t, "0.30.0").dir, Stable: true, RejectAuth: true})
	r := proxyRig(t, srv)
	res := r.runEnv([]string{"GH_TOKEN=ghp_testtoken123"})
	r.assertOK(res)
	if !strings.Contains(res.stderr, "GitHub rejected GH_TOKEN/GITHUB_TOKEN") {
		t.Errorf("stderr lacks the rejected-token warning:\n%s", res.stderr)
	}
	assertNoToken(t, res, "ghp_testtoken123")
	withAuth, without := 0, 0
	for _, req := range srv.Requests() {
		if !isListing(req.Path) {
			continue
		}
		if req.Authorization != "" {
			withAuth++
		} else {
			without++
		}
	}
	if withAuth == 0 || without == 0 {
		t.Errorf("listing requested %d times with and %d without Authorization: %+v", withAuth, without, srv.Requests())
	}
}

func TestTokenNotInXtrace(t *testing.T) {
	t.Parallel()
	srv := serve(t, buildDist(t, "0.30.0"), true)
	r := proxyRig(t, srv)
	r.xtrace = true
	res := r.runEnv([]string{"GH_TOKEN=ghp_testtoken123"})
	r.assertOK(res)
	assertNoToken(t, res, "ghp_testtoken123")
	if !strings.Contains(res.stderr, "+ ") {
		t.Errorf("stderr has no xtrace output:\n%s", res.stderr)
	}
}

func TestAgiSymlink(t *testing.T) {
	t.Parallel()
	t.Run("symlink is replaced", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		if err := os.MkdirAll(r.binDir(), 0o755); err != nil {
			t.Fatal(err)
		}
		const wrapper = "#!/bin/sh\necho typescript\n"
		target := filepath.Join(t.TempDir(), "ts-agi")
		writeFile(t, target, []byte(wrapper), 0o755)
		agi := filepath.Join(r.binDir(), "agi")
		if err := os.Symlink(target, agi); err != nil {
			t.Fatal(err)
		}

		res := r.run()
		r.assertOK(res)
		if info, err := os.Lstat(agi); err != nil || !info.Mode().IsRegular() {
			t.Errorf("agi is not a regular file (err %v)", err)
		}
		if got := r.agiVersion(); got != "0.30.0" {
			t.Errorf("agi --version = %q", got)
		}
		if data, _ := os.ReadFile(target); string(data) != wrapper {
			t.Errorf("symlink target changed: %q", data)
		}
		if !strings.Contains(res.stderr, "replacing the symlink") {
			t.Errorf("stderr lacks warning:\n%s", res.stderr)
		}
	})
	t.Run("directory is refused", func(t *testing.T) {
		t.Parallel()
		r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
		agi := filepath.Join(r.binDir(), "agi")
		if err := os.MkdirAll(agi, 0o755); err != nil {
			t.Fatal(err)
		}
		res := r.run()
		if res.code == 0 {
			t.Errorf("exit 0, want failure; stderr:\n%s", res.stderr)
		}
		if info, err := os.Lstat(agi); err != nil || !info.IsDir() {
			t.Errorf("agi directory changed (err %v)", err)
		}
		if r.installed("agi.receipt.json") {
			t.Errorf("receipt was written")
		}
	})
}

func TestBinDirGlobRejected(t *testing.T) {
	t.Parallel()
	r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
	res := r.run("--bin-dir", filepath.Join(r.home, "b*n"))
	r.assertFailed(res, "must not contain")
	r.assertNothingInstalled()
}

// availableShells maps a shell name to its argv prefix; absent shells are nil.
func availableShells() map[string][]string {
	shells := map[string][]string{"sh": nil, "dash": nil, "busybox sh": nil}
	if p, err := exec.LookPath("sh"); err == nil {
		shells["sh"] = []string{p}
	}
	if p, err := exec.LookPath("dash"); err == nil {
		shells["dash"] = []string{p}
	}
	bb := paths.FromOS().Var("AGI_TEST_BUSYBOX")
	if bb == "" {
		bb, _ = exec.LookPath("busybox")
	}
	if bb != "" {
		if _, err := os.Stat(bb); err == nil {
			shells["busybox sh"] = []string{bb, "sh"}
		}
	}
	return shells
}

func TestShellMatrix(t *testing.T) {
	t.Parallel()
	shells := availableShells()
	for _, name := range []string{"sh", "dash", "busybox sh"} {
		argv := shells[name]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if argv == nil {
				t.Skipf("%s not available", name)
			}
			t.Run("stable happy path", func(t *testing.T) {
				t.Parallel()
				r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
				r.shell = argv
				r.assertOK(r.run())
				if got := r.agiVersion(); got != "0.30.0" {
					t.Errorf("agi --version = %q", got)
				}
				r.assertAliases()
				if rc := r.receipt(); rc.Version != "0.30.0" || rc.Signature != "none" {
					t.Errorf("receipt = %+v", rc)
				}
			})
			t.Run("pre json", func(t *testing.T) {
				t.Parallel()
				r := newRig(t, servePreCutover(t, buildDist(t, "0.30.0-alpha.1")))
				r.shell = argv
				res := r.run("--pre", "--json")
				r.assertOK(res)
				doc := parseJSON(t, res.stdout)
				if doc["ok"] != true || doc["version"] != "0.30.0-alpha.1" || doc["repo"] != repoLegacyPre {
					t.Errorf("doc = %v", doc)
				}
			})
			t.Run("checksum mismatch", func(t *testing.T) {
				t.Parallel()
				r := newRig(t, serve(t, buildDist(t, "0.30.0", func(s []sumEntry) []sumEntry {
					for i := range s {
						s[i].hash = strings.Repeat("0", 64)
					}
					return s
				}), true).URL)
				r.shell = argv
				r.assertFailed(r.run(), "checksum mismatch")
				r.assertNothingInstalled()
			})
			t.Run("dry run", func(t *testing.T) {
				t.Parallel()
				r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
				r.shell = argv
				res := r.run("--dry-run", "--json")
				r.assertOK(res)
				if doc := parseJSON(t, res.stdout); doc["dry_run"] != true {
					t.Errorf("doc = %v", doc)
				}
				if _, err := os.Stat(r.binDir()); !os.IsNotExist(err) {
					t.Errorf("bin dir exists after dry run (err %v)", err)
				}
			})
			t.Run("uninstall", func(t *testing.T) {
				t.Parallel()
				r := newRig(t, serve(t, buildDist(t, "0.30.0"), true).URL)
				r.shell = argv
				r.assertOK(r.run())
				r.assertOK(r.run("--uninstall"))
				r.assertNothingInstalled()
			})
		})
	}
}
