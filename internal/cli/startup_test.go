package cli

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/startup"
	"github.com/elvisgastelum/agent-config/internal/version"
)

const tsRecord = `{"kind":"file","runtime":"claude","component":"c","path":"/p","label":"l","version":"0.26.0"}`

func seedTSManifest(t *testing.T, home string) {
	t.Helper()
	dir := filepath.Join(home, ".local", "state", "agent-config")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":1,"records":[`+tsRecord+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestStartupNoticeOnStatus(t *testing.T) {
	home := contentEnv(t)
	seedTSManifest(t, home)
	_, _, errs := run("status")
	if !strings.Contains(errs, "agent-config: notice: a TypeScript agent-config install is not taken over yet (1 record from the TypeScript CLI)") ||
		strings.Count(errs, "notice:") != 1 {
		t.Errorf("stderr = %q", errs)
	}
}

func TestNoNoticeOnHookAndStatusline(t *testing.T) {
	home := contentEnv(t)
	seedTSManifest(t, home)
	withStdin(t, `{}`)
	if _, _, errs := run("statusline"); strings.Contains(errs, "notice:") {
		t.Errorf("statusline stderr = %q", errs)
	}
	withStdin(t, `{}`)
	if _, _, errs := run("hook", "read-guard"); strings.Contains(errs, "notice:") {
		t.Errorf("hook stderr = %q", errs)
	}
}

func TestOlderLayoutRefusedBeforeMigration(t *testing.T) {
	home := contentEnv(t)
	legacy := filepath.Join(home, ".config", "model-ladder")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errs := run("status")
	if code != ExitFailure || out != "" {
		t.Errorf("code=%d out=%q", code, out)
	}
	if !strings.Contains(errs, "older than 0.26") || !strings.Contains(errs, "found: "+filepath.FromSlash("~/.config/model-ladder")) {
		t.Errorf("stderr = %q", errs)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Errorf("legacy dir gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "agent-config")); !os.IsNotExist(err) {
		t.Errorf("agent-config dir created: %v", err)
	}
}

func TestDoctorFailsWithTSCheckout(t *testing.T) {
	home := contentEnv(t)
	cli := filepath.Join(home, ".local", "share", "agent-config", "dist", "cli.mjs")
	if err := os.MkdirAll(filepath.Dir(cli), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"doctor"}, {"doctor", "--json"}} {
		code, out, _ := run(args...)
		if code != ExitFailure {
			t.Errorf("%v: code = %d", args, code)
		}
		if args[len(args)-1] == "doctor" && !strings.Contains(out, "warn typescript install") {
			t.Errorf("out = %q", out)
		}
	}
}

func TestDoctorCleanUnchanged(t *testing.T) {
	contentEnv(t)
	code, out, _ := run("doctor")
	if code != ExitOK || strings.Contains(out, "typescript install") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

// treeState walks root recording the mode, size and content hash of every entry.
func treeState(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sum := ""
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum = fmt.Sprintf("%x", sha256.Sum256(data))
		}
		out[path] = fmt.Sprintf("%v %d %s", info.Mode(), info.Size(), sum)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func withVersion(t *testing.T, v string) {
	t.Helper()
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = v
}

// seedGoInstall installs the ladder for claude as 0.30.0, deletes one installed file so a
// re-apply would visibly restore it, then makes the binary 0.31.0. It returns HOME and the
// deleted file.
func seedGoInstall(t *testing.T) (home, deleted string) {
	t.Helper()
	home = contentEnv(t)
	withVersion(t, "0.30.0")
	runWant(t, 0, "install", "--runtime", "claude", "--yes")
	deleted = filepath.Join(home, ".claude", "agents", "ladder-read-fast.md")
	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}
	version.Version = "0.31.0"
	return home, deleted
}

func markerFile(home string) string {
	return filepath.Join(home, ".local", "state", "agent-config", startup.MarkerFile)
}

func TestStartupReapplySkippedInvocations(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		stdin string
	}{
		{"version", []string{"--version"}, ""},
		{"help flag", []string{"--help"}, ""},
		{"help command", []string{"help"}, ""},
		{"command help", []string{"apply", "--help"}, ""},
		{"hook", []string{"hook", "read-guard"}, "{}"},
		{"statusline", []string{"statusline"}, "{}"},
		{"delegate", []string{"delegate", "--help"}, ""},
		{"delegate bare", []string{"delegate"}, ""},
		{"dry run", []string{"install", "--dry-run"}, ""},
		{"finish-upgrade", []string{"finish-upgrade"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, _ := seedGoInstall(t)
			before := treeState(t, home)
			if c.stdin != "" {
				withStdin(t, c.stdin)
			}
			_, _, errs := run(c.args...)
			if strings.Contains(errs, "re-applied") || strings.Contains(errs, "start-up re-apply") {
				t.Errorf("stderr = %q", errs)
			}
			if after := treeState(t, home); !reflect.DeepEqual(before, after) {
				t.Errorf("tree changed")
			}
			if _, err := os.Stat(markerFile(home)); !os.IsNotExist(err) {
				t.Errorf("marker written: %v", err)
			}
		})
	}
}

func TestStartupReapplyOnStatus(t *testing.T) {
	home, deleted := seedGoInstall(t)
	_, _, errs := run("status")
	if !strings.Contains(errs, "agent-config: re-applied the configuration for 0.31.0 after an upgrade: user scope\n") ||
		strings.Count(errs, "re-applied") != 1 {
		t.Errorf("stderr = %q", errs)
	}
	if _, err := os.Stat(deleted); err != nil {
		t.Errorf("file not restored: %v", err)
	}
	data, err := os.ReadFile(markerFile(home))
	if err != nil || string(data) != `{"format":1,"version":"0.31.0"}`+"\n" {
		t.Errorf("marker = %q, %v", data, err)
	}
	before := treeState(t, home)
	_, _, errs = run("status")
	if strings.Contains(errs, "re-applied") {
		t.Errorf("second run stderr = %q", errs)
	}
	if after := treeState(t, home); !reflect.DeepEqual(before, after) {
		t.Error("second run changed the tree")
	}
}

func TestStartupReapplyFailureWarnsAndRetries(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not apply to root")
	}
	if runtime.GOOS == "windows" {
		t.Skip("chmod 0555 does not make a Windows directory read-only for file creation, so the re-apply never fails")
	}
	home, deleted := seedGoInstall(t)
	dir := filepath.Dir(deleted)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if !restored {
			restored = true
			_ = os.Chmod(dir, 0o755)
		}
	}
	t.Cleanup(restore)
	for i := 0; i < 2; i++ {
		code, out, errs := run("status")
		if code != ExitOK || out == "" {
			t.Errorf("run %d: code=%d out=%q", i, code, out)
		}
		if !strings.Contains(errs, "agent-config: warning: start-up re-apply failed:") || !strings.Contains(errs, "it runs again on the next start") {
			t.Errorf("run %d: stderr = %q", i, errs)
		}
		// The failed re-apply pins the marker to the version it started from, so it retries.
		if data, err := os.ReadFile(markerFile(home)); err != nil || string(data) != `{"format":1,"version":"0.30.0"}`+"\n" {
			t.Errorf("run %d: marker = %q, %v", i, data, err)
		}
	}
	restore()
	code, out, errs := run("status")
	if code != ExitOK || out == "" || strings.Contains(errs, "warning") {
		t.Errorf("third run: code=%d out=%q stderr=%q", code, out, errs)
	}
	if data, err := os.ReadFile(markerFile(home)); err != nil || string(data) != `{"format":1,"version":"0.31.0"}`+"\n" {
		t.Errorf("third run: marker = %q, %v", data, err)
	}
}

func TestStartupReapplySkippedWithTSInstall(t *testing.T) {
	home := contentEnv(t)
	seedTSManifest(t, home)
	withVersion(t, "0.31.0")
	before := treeState(t, home)
	_, _, errs := run("status")
	if !strings.Contains(errs, "notice: a TypeScript agent-config install is not taken over yet") || strings.Contains(errs, "re-applied") {
		t.Errorf("stderr = %q", errs)
	}
	if after := treeState(t, home); !reflect.DeepEqual(before, after) {
		t.Error("tree changed")
	}
	if _, err := os.Stat(markerFile(home)); !os.IsNotExist(err) {
		t.Errorf("marker written: %v", err)
	}
}
