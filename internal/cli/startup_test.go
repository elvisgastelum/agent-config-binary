package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if !strings.Contains(errs, "older than 0.26") || !strings.Contains(errs, "found: ~/.config/model-ladder") {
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
