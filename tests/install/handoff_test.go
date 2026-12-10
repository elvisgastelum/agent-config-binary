package install_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const handoffVersion = "0.30.0"

// fakeFinishAgi is an agi that logs finish-upgrade calls and acts by FAKE_FU.
const fakeFinishAgi = `#!/bin/sh
case "${1:-}" in
--version) echo ` + handoffVersion + ` ;;
finish-upgrade)
	if read -r _; then s=data; else s=empty; fi
	echo "$* stdin=$s path=${PATH%%:*}" >> "$FAKE_FU_LOG"
	case "${FAKE_FU:-}" in
	ok)
		rm -f "$FAKE_TS_BIN/agi" "$FAKE_TS_BIN/agent-config" "$FAKE_TS_BIN/model-ladder"
		rm -rf "$FAKE_TS_HOME/dist"
		exit 0 ;;
	fail)
		rm -f "$FAKE_TS_BIN/agi" "$FAKE_TS_BIN/agent-config" "$FAKE_TS_BIN/model-ladder"
		echo 'error: finish-upgrade failed: forced' >&2
		exit 1 ;;
	partial)
		echo 'error: the TypeScript checkout and wrappers were left: forced' >&2
		exit 1 ;;
	*) exit 2 ;;
	esac ;;
esac
`

// tsInstall is a fake TypeScript install written by writeTS.
type tsInstall struct {
	home, bin string
	wrapper   []byte
}

// writeTS writes dist/cli.mjs under home, the agent-config and model-ladder
// wrappers in bin, and agi as a relative symlink to agent-config.
func writeTS(t *testing.T, home, bin string) tsInstall {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "dist"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(home, "dist", "cli.mjs"), []byte("// cli\n"), 0o644)
	wrapper := []byte(fmt.Sprintf("#!/bin/sh\nexport AGENT_CONFIG_HOME='%s'\nexport AGENT_CONFIG_BIN_DIR='%s'\nexec node '%s/dist/cli.mjs' \"$@\"\n", home, bin, home))
	for _, n := range []string{"agent-config", "model-ladder"} {
		writeFile(t, filepath.Join(bin, n), wrapper, 0o755)
	}
	if err := os.Symlink("agent-config", filepath.Join(bin, "agi")); err != nil {
		t.Fatal(err)
	}
	return tsInstall{home, bin, wrapper}
}

// handoffRig serves the fake-finish dist and returns a rig plus the log path.
func handoffRig(t *testing.T) (*rig, string) {
	t.Helper()
	d := buildDistAgi(t, handoffVersion, []byte(fakeFinishAgi))
	r := newRig(t, serve(t, d, true).URL)
	return r, filepath.Join(t.TempDir(), "fu.log")
}

func (r *rig) fuEnv(ts tsInstall, mode, log string) []string {
	return []string{"FAKE_FU=" + mode, "FAKE_FU_LOG=" + log, "FAKE_TS_HOME=" + ts.home, "FAKE_TS_BIN=" + ts.bin}
}

// withPath returns a PATH entry for runEnv with dir first.
func (r *rig) withPath(dir string) string {
	return "PATH=" + dir + string(os.PathListSeparator) + r.fakeDir + string(os.PathListSeparator) + sanitizedPath(r.t)
}

func assertAliasesIn(t *testing.T, bin string) {
	t.Helper()
	for _, n := range []string{"agent-config", "model-ladder"} {
		target, err := os.Readlink(filepath.Join(bin, n))
		if err != nil || target != "agi" {
			t.Errorf("%s: link target %q (err %v), want agi", n, target, err)
		}
	}
}

func assertGoAgiIn(t *testing.T, bin string) {
	t.Helper()
	info, err := os.Lstat(filepath.Join(bin, "agi"))
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("agi in %s: %v (err %v), want regular file", bin, info, err)
	}
	if _, err := os.Stat(filepath.Join(bin, "agi.receipt.json")); err != nil {
		t.Errorf("receipt missing: %v", err)
	}
}

func assertLog(t *testing.T, log, wantPath string) {
	t.Helper()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("finish-upgrade was not called: %v", err)
	}
	got := string(data)
	for _, want := range []string{"finish-upgrade --yes", "stdin=empty", "path=" + wantPath} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
}

func assertNoLog(t *testing.T, log string) {
	t.Helper()
	if _, err := os.Stat(log); err == nil {
		t.Errorf("finish-upgrade was called")
	}
}

// assertRolledBack checks that no Go agi was installed and the wrappers are
// back byte-identical.
func assertRolledBack(t *testing.T, ts tsInstall) {
	t.Helper()
	target, err := os.Readlink(filepath.Join(ts.bin, "agi"))
	if err != nil || target != "agent-config" {
		t.Errorf("agi: link target %q (err %v), want agent-config", target, err)
	}
	for _, n := range []string{"agent-config", "model-ladder"} {
		p := filepath.Join(ts.bin, n)
		data, err := os.ReadFile(p)
		if err != nil || !bytes.Equal(data, ts.wrapper) {
			t.Errorf("%s not restored byte-identical (err %v)", n, err)
		}
		if info, err := os.Stat(p); err == nil && info.Mode().Perm() != 0o755 {
			t.Errorf("%s mode = %v, want 0755", n, info.Mode().Perm())
		}
	}
	if _, err := os.Stat(filepath.Join(ts.bin, "agi.receipt.json")); err == nil {
		t.Errorf("receipt was written")
	}
	if _, err := os.Stat(filepath.Join(ts.home, "dist", "cli.mjs")); err != nil {
		t.Errorf("dist/cli.mjs: %v", err)
	}
}

func TestHandoffDefaultFolders(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(r.home, ".local", "share", "agent-config"), r.binDir())

	res := r.runEnv(r.fuEnv(ts, "ok", log), "--json")
	r.assertOK(res)
	if got := r.agiVersion(); got != handoffVersion {
		t.Errorf("agi --version = %q", got)
	}
	assertGoAgiIn(t, r.binDir())
	r.assertAliases()
	assertLog(t, log, r.binDir())
	doc := parseJSON(t, res.stdout)
	if doc["handoff"] != ts.home {
		t.Errorf("handoff = %v, want %q", doc["handoff"], ts.home)
	}
}

func TestHandoffCustomFoldersFromEnv(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "bin"))

	env := append(r.fuEnv(ts, "ok", log), "AGENT_CONFIG_HOME="+ts.home, "AGENT_CONFIG_BIN_DIR="+ts.bin, r.withPath(ts.bin))
	r.assertOK(r.runEnv(env))
	assertGoAgiIn(t, ts.bin)
	assertAliasesIn(t, ts.bin)
	assertLog(t, log, ts.bin)
	r.assertNothingInstalled()
}

func TestHandoffBinDirNotOnPathRefused(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "bin"))

	env := append(r.fuEnv(ts, "ok", log), "AGENT_CONFIG_HOME="+ts.home, "AGENT_CONFIG_BIN_DIR="+ts.bin)
	res := r.runEnv(env)
	r.assertFailed(res, "not on PATH")
	assertNoLog(t, log)
	assertRolledBack(t, ts)
	r.assertNothingInstalled()
}

func TestHandoffWrapperOnPath(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(t.TempDir(), "home"), filepath.Join(t.TempDir(), "bin"))

	env := append(r.fuEnv(ts, "ok", log), r.withPath(ts.bin))
	r.assertOK(r.runEnv(env))
	assertGoAgiIn(t, ts.bin)
	assertAliasesIn(t, ts.bin)
	assertLog(t, log, ts.bin)
	r.assertNothingInstalled()
}

func TestHandoffFailureRollsBack(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(r.home, ".local", "share", "agent-config"), r.binDir())

	res := r.runEnv(r.fuEnv(ts, "fail", log))
	r.assertFailed(res, "finish-upgrade failed")
	assertLog(t, log, r.binDir())
	assertRolledBack(t, ts)
}

func TestHandoffCrashRollsBack(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(r.home, ".local", "share", "agent-config"), r.binDir())

	res := r.runEnv(r.fuEnv(ts, "crash", log))
	r.assertFailed(res, "finish-upgrade failed")
	assertLog(t, log, r.binDir())
	assertRolledBack(t, ts)
}

func TestHandoffPartialInstallsAgi(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(r.home, ".local", "share", "agent-config"), r.binDir())

	res := r.runEnv(r.fuEnv(ts, "partial", log))
	r.assertFailed(res, "run install.sh again")
	assertGoAgiIn(t, r.binDir())
	if got := r.agiVersion(); got != handoffVersion {
		t.Errorf("agi --version = %q", got)
	}
}

func TestNoTSInstallNoHandoff(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := tsInstall{home: filepath.Join(r.home, ".local", "share", "agent-config"), bin: r.binDir()}

	res := r.runEnv(r.fuEnv(ts, "ok", log), "--json")
	r.assertOK(res)
	assertNoLog(t, log)
	if _, ok := parseJSON(t, res.stdout)["handoff"]; ok {
		t.Errorf("JSON has a handoff key:\n%s", res.stdout)
	}
	if got := r.agiVersion(); got != handoffVersion {
		t.Errorf("agi --version = %q", got)
	}
	r.assertAliases()
}

func TestHandoffDryRun(t *testing.T) {
	t.Parallel()
	r, log := handoffRig(t)
	ts := writeTS(t, filepath.Join(r.home, ".local", "share", "agent-config"), r.binDir())

	res := r.runEnv(r.fuEnv(ts, "ok", log), "--dry-run", "--json")
	r.assertOK(res)
	if doc := parseJSON(t, res.stdout); doc["handoff"] != ts.home {
		t.Errorf("handoff = %v, want %q", doc["handoff"], ts.home)
	}
	assertNoLog(t, log)
	assertRolledBack(t, ts)
}
