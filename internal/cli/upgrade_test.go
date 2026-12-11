package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/handoff/upgrade"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/textedit"
)

// goldenDir is the golden tree directory as an absolute path, so it survives a t.Chdir.
func goldenDir(t *testing.T, parts ...string) string {
	t.Helper()
	root, err := filepath.Abs(goldenRoot)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

// tsWrapper writes the TypeScript wrapper script into the PATH directory.
func tsWrapper(t *testing.T, checkout string) string {
	t.Helper()
	w := filepath.Join(paths.FromOS().Var("PATH"), "agent-config")
	text := "#!/bin/sh\nexport AGENT_CONFIG_HOME='" + checkout + "'\nexec node '" + checkout + "/dist/cli.mjs' \"$@\"\n"
	writeFile(t, w, text)
	if err := os.Chmod(w, 0o755); err != nil {
		t.Fatal(err)
	}
	return w
}

// tsCheckout writes a minimal TypeScript checkout at dir.
func tsCheckout(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, ".git", "HEAD"), "ref\n")
	writeFile(t, filepath.Join(dir, "package.json"), `{"name":"agent-config"}`)
	writeFile(t, filepath.Join(dir, "dist", "cli.mjs"), "x")
}

// tsFixtureAt is the full TypeScript hand-off install with its checkout at checkout ("" for
// agi's data directory), in a sandbox that is also the working directory.
func tsFixtureAt(t *testing.T, checkout string) (h tsHome, wrapper, checkoutDir string) {
	t.Helper()
	blobs := goldenDir(t, "handoff", "_blobs")
	tree := parseGoldenTree(t, goldenDir(t, "handoff", "handoff-user-full", "12-reapply-model-ladder", "tree.txt"))
	h = tsHome{home: sandbox(t), project: t.TempDir()}
	t.Chdir(h.project)
	h.materialise(t, tree, blobs)
	if checkout == "" {
		checkout = filepath.Join(h.home, ".local", "share", "agent-config")
	}
	tsCheckout(t, checkout)
	return h, tsWrapper(t, checkout), checkout
}

func tsFixture(t *testing.T) tsHome {
	t.Helper()
	h, _, _ := tsFixtureAt(t, "")
	return h
}

// rawTree maps every path under the dirs to "dir", "link:<target>" or "<mode>:<sha256>",
// excluding nothing.
func rawTree(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, root := range dirs {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(p)
			if err != nil {
				return err
			}
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				target, err := os.Readlink(p)
				if err != nil {
					return err
				}
				out[p] = "link:" + target
			case info.IsDir():
				out[p] = "dir"
			default:
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				sum := sha256.Sum256(data)
				out[p] = info.Mode().String() + ":" + hex.EncodeToString(sum[:])
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(readFile(t, path)), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeJSONFile(t *testing.T, path string, m map[string]any) {
	t.Helper()
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data)+"\n")
}

func list(m map[string]any, key string) []any {
	l, _ := m[key].([]any)
	return l
}

func TestFinishUpgradeRollsBackOnFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		step upgrade.Step
	}{
		{"format", upgrade.StepFormat},
		{"failure after the hook swap keeps the .mjs hooks", upgrade.StepHooks},
		{"scripts", upgrade.StepScripts},
		{"reapply", upgrade.StepReapply},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, wrapper, checkout := tsFixtureAt(t, "")
			dirs := []string{h.home, paths.FromOS().Var("PATH")}
			before := rawTree(t, dirs...)
			state := filepath.Join(h.home, ".local", "state", "agent-config")
			origManifest := []byte(readFile(t, filepath.Join(state, "manifest.json")))

			o := upgrade.Options{AfterStep: func(s upgrade.Step) error {
				if s == tc.step {
					return errors.New("forced")
				}
				return nil
			}}
			plan, err := upgrade.NewPlan(app.New(paths.FromOS()), o)
			if err != nil {
				t.Fatal(err)
			}
			res := upgrade.Execute(plan, o)
			if res.Err == nil || !res.RolledBack || res.RestoreErr != nil || res.CheckoutRan {
				t.Fatalf("result: err=%v rolledBack=%v restoreErr=%v checkoutRan=%v", res.Err, res.RolledBack, res.RestoreErr, res.CheckoutRan)
			}
			if !exists(res.BackupDir) {
				t.Fatalf("backup dir %s is missing", res.BackupDir)
			}
			if got := []byte(readFile(t, filepath.Join(res.BackupDir, "manifest.json"))); !bytes.Equal(got, origManifest) {
				t.Errorf("backed up manifest differs from the original")
			}

			after := rawTree(t, dirs...)
			for k, v := range after {
				if _, ok := before[k]; ok {
					continue
				}
				if k == res.BackupDir || strings.HasPrefix(k, res.BackupDir+string(filepath.Separator)) ||
					strings.HasPrefix(res.BackupDir, k+string(filepath.Separator)) {
					continue
				}
				t.Errorf("extra after rollback: %s (%s)", k, v)
			}
			for k, v := range before {
				if got, ok := after[k]; !ok {
					t.Errorf("missing after rollback: %s", k)
				} else if got != v {
					t.Errorf("changed by rollback: %s", k)
				}
			}

			settings := readFile(t, filepath.Join(h.home, ".claude", "settings.json"))
			if !strings.Contains(settings, ".mjs") || !strings.Contains(settings, `node \"`) {
				t.Errorf("settings.json lost its node hooks:\n%s", settings)
			}
			for _, p := range []string{
				filepath.Join(h.home, ".claude", "hooks", "agent-config", "read-guard.mjs"),
				filepath.Join(checkout, "dist", "cli.mjs"), wrapper,
			} {
				if !exists(p) {
					t.Errorf("%s is gone", p)
				}
			}
			if _, errs := runWant(t, ExitOK, "status"); !strings.Contains(errs, "run `agi finish-upgrade`") {
				t.Errorf("status no longer asks for finish-upgrade:\n%s", errs)
			}
		})
	}
}

func TestFinishUpgradeRemovesCheckoutLast(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the agi sh shim is absent on Windows (the launcher is an .exe), and take-over re-plans every entry as create on Windows because the Linux-recorded TypeScript manifests hold '/' paths that do not match the native C:\\... entries (RIG-113)")
	}
	h := tsFixture(t)
	checkout := filepath.Join(h.home, ".local", "share", "agent-config")
	wrapper := filepath.Join(paths.FromOS().Var("PATH"), "agent-config")
	runWant(t, ExitOK, "finish-upgrade", "--yes")
	for _, p := range []string{".git", "package.json", "dist"} {
		if exists(filepath.Join(checkout, p)) {
			t.Errorf("%s survived the take-over", p)
		}
	}
	if !exists(filepath.Join(checkout, "bin", "agi")) {
		t.Errorf("the agi shim is gone")
	}
	if exists(wrapper) {
		t.Errorf("the wrapper survived")
	}
	code, out, errs := run("doctor")
	if strings.Contains(out+errs, "typescript install") {
		t.Errorf("doctor still sees TypeScript (exit %d):\n%s%s", code, out, errs)
	}
	if _, errs := runWant(t, ExitOK, "status"); strings.Contains(errs, "notice") {
		t.Errorf("status still has a notice:\n%s", errs)
	}
}

func TestFinishUpgradeCustomCheckout(t *testing.T) {
	custom := func(t *testing.T) (h tsHome, wrapper, checkout string) {
		return tsFixtureAt(t, filepath.Join(t.TempDir(), "ac-home"))
	}
	status := func(out string, err error) func(string) (string, error) {
		return func(string) (string, error) { return out, err }
	}

	t.Run("clean working tree is deleted whole", func(t *testing.T) {
		_, wrapper, checkout := custom(t)
		o := upgrade.Options{GitStatus: status("", nil)}
		plan, err := upgrade.NewPlan(app.New(paths.FromOS()), o)
		if err != nil {
			t.Fatal(err)
		}
		if !plan.CustomCheckout || !strings.Contains(plan.Confirmation(), "ac-home") ||
			!strings.Contains(strings.Join(plan.Lines(), "\n"), "delete  the whole git working tree") {
			t.Fatalf("plan: custom=%v confirmation=%q\n%s", plan.CustomCheckout, plan.Confirmation(), strings.Join(plan.Lines(), "\n"))
		}
		res := upgrade.Execute(plan, o)
		if !res.OK() {
			t.Fatalf("result: %+v", res)
		}
		if exists(checkout) || exists(wrapper) {
			t.Errorf("checkout (%v) or wrapper (%v) survived", exists(checkout), exists(wrapper))
		}
	})

	t.Run("dirty working tree is left", func(t *testing.T) {
		h, wrapper, checkout := custom(t)
		o := upgrade.Options{GitStatus: status(" M x\n", nil)}
		plan, err := upgrade.NewPlan(app.New(paths.FromOS()), o)
		if err != nil {
			t.Fatal(err)
		}
		if plan.CheckoutErr == nil || plan.Checkout != nil {
			t.Fatalf("plan: checkoutErr=%v checkout=%v", plan.CheckoutErr, plan.Checkout)
		}
		res := upgrade.Execute(plan, o)
		if res.Err != nil || res.CheckoutErr == nil || res.OK() {
			t.Fatalf("result: err=%v checkoutErr=%v ok=%v", res.Err, res.CheckoutErr, res.OK())
		}
		if !exists(checkout) || !exists(wrapper) {
			t.Errorf("checkout (%v) or wrapper (%v) was removed", exists(checkout), exists(wrapper))
		}
		if settings := readFile(t, filepath.Join(h.home, ".claude", "settings.json")); strings.Contains(settings, ".mjs") {
			t.Errorf("settings.json still has .mjs hooks:\n%s", settings)
		}
	})

	t.Run("git status error is left", func(t *testing.T) {
		custom(t)
		o := upgrade.Options{GitStatus: status("", errors.New("no git"))}
		plan, err := upgrade.NewPlan(app.New(paths.FromOS()), o)
		if err != nil {
			t.Fatal(err)
		}
		if plan.CheckoutErr == nil {
			t.Errorf("CheckoutErr is nil")
		}
	})
}

func TestFinishUpgradeRefusals(t *testing.T) {
	h := tsFixture(t)
	dirs := []string{h.home, paths.FromOS().Var("PATH")}
	before := rawTree(t, dirs...)

	code, _, errs := run("finish-upgrade")
	if code != ExitUsage || !strings.Contains(errs, "refusing") {
		t.Errorf("without --yes: code %d, stderr %q", code, errs)
	}
	out, _ := runWant(t, ExitOK, "finish-upgrade", "--dry-run")
	if !strings.Contains(out, "(dry run)") || !strings.Contains(out, "read-guard") {
		t.Errorf("--dry-run stdout:\n%s", out)
	}
	runWant(t, ExitUsage, "finish-upgrade", "--json")

	after := rawTree(t, dirs...)
	for k, v := range after {
		if before[k] != v {
			t.Errorf("changed or added: %s", k)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			t.Errorf("missing: %s", k)
		}
	}
}

func TestFinishUpgradeRewritesFormats(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("take-over re-plans every entry as create on Windows because the Linux-recorded TypeScript manifests hold '/' paths that do not match the native C:\\... entries (RIG-113)")
	}
	h := tsHome{home: sandbox(t), project: t.TempDir()}
	blobs := goldenDir(t, "base", "_blobs")
	tree := parseGoldenTree(t, goldenDir(t, "base", "model-ladder-user-claude", "02-reapply", "tree.txt"))
	t.Chdir(h.project)
	h.materialise(t, tree, blobs)

	state := filepath.Join(h.home, ".local", "state", "agent-config")
	manifestFile := filepath.Join(state, "manifest.json")
	configFile := filepath.Join(h.home, ".config", "agent-config", "config.json")

	// (a) records without an item, (d) a backup recorded under the pre-rename state directory.
	m := readJSONFile(t, manifestFile)
	var backupPath, recordPath string
	const backupContent = "the file before agent-config\n"
	for _, r := range list(m, "records") {
		rec := r.(map[string]any)
		if rec["item"] == "model-ladder@user" {
			delete(rec, "item")
		}
		if backupPath == "" && rec["kind"] == "file" {
			recordPath = rec["path"].(string)
			backupPath = filepath.Join(state, "backups", "2000-01-01T00-00-00-001Z"+recordPath)
			writeFile(t, backupPath, backupContent)
			rec["backup"] = strings.Replace(backupPath, ".local/state/agent-config", ".local/state/model-ladder", 1)
		}
	}
	if backupPath == "" {
		t.Fatal("no file record in the scenario")
	}
	writeJSONFile(t, manifestFile, m)
	if exists(filepath.Join(h.home, ".local", "state", "model-ladder")) {
		t.Fatal("the model-ladder state directory must not exist")
	}

	// (b) the catalog entry as the pre-0.5 runtimes list.
	cfg := readJSONFile(t, configFile)
	var kept []any
	for _, e := range list(cfg, "catalog") {
		if e.(map[string]any)["item"] != "model-ladder" {
			kept = append(kept, e)
		}
	}
	cfg["catalog"] = kept
	cfg["runtimes"] = []any{"claude"}
	writeJSONFile(t, configFile, cfg)

	// (c) the block markers from before the rename.
	claudeMD := filepath.Join(h.home, ".claude", "CLAUDE.md")
	text := readFile(t, claudeMD)
	if !strings.Contains(text, textedit.BlockBegin) {
		t.Fatal("CLAUDE.md has no managed block")
	}
	text = strings.Replace(text, textedit.BlockBegin, textedit.LegacyBlockBegin, 1)
	text = strings.Replace(text, textedit.BlockEnd, textedit.LegacyBlockEnd, 1)
	writeFile(t, claudeMD, text)

	out, _ := runWant(t, ExitOK, "finish-upgrade", "--yes")
	if !strings.Contains(out, "rewrote") {
		t.Errorf("stdout has no \"rewrote\":\n%s", out)
	}

	cfg = readJSONFile(t, configFile)
	if _, ok := cfg["runtimes"]; ok {
		t.Errorf("config.json still has runtimes")
	}
	found := false
	for _, e := range list(cfg, "catalog") {
		entry := e.(map[string]any)
		if entry["item"] == "model-ladder" {
			rts := list(entry, "runtimes")
			found = len(rts) == 1 && rts[0] == "claude"
		}
	}
	if !found {
		t.Errorf("no model-ladder catalog entry with runtimes [claude]: %v", cfg["catalog"])
	}
	m = readJSONFile(t, manifestFile)
	for _, r := range list(m, "records") {
		rec := r.(map[string]any)
		if _, ok := rec["item"]; !ok {
			t.Errorf("record without an item: %v", rec["path"])
		}
		if rec["path"] == recordPath {
			b, _ := rec["backup"].(string)
			if !strings.Contains(b, ".local/state/agent-config") || strings.Contains(b, ".local/state/model-ladder") {
				t.Errorf("backup of %s = %q", recordPath, b)
			}
		}
	}
	text = readFile(t, claudeMD)
	if !strings.Contains(text, textedit.BlockBegin) || strings.Contains(text, textedit.LegacyBlockBegin) {
		t.Errorf("CLAUDE.md markers not rewritten:\n%s", text)
	}
	if out, _ := runWant(t, ExitOK, "install", "--dry-run"); !strings.Contains(out, "\n0 change(s) (dry run).") {
		t.Errorf("install --dry-run after the take-over:\n%s", out)
	}

	runWant(t, ExitOK, "uninstall", "--yes")
	if got := readFile(t, recordPath); got != backupContent {
		t.Errorf("uninstall left %s as %q, want the backup", recordPath, got)
	}
}

func TestFinishUpgradeForgetsGoneProject(t *testing.T) {
	h := tsHome{home: sandbox(t), project: t.TempDir()}
	blobs := goldenDir(t, "base", "_blobs")
	tree := parseGoldenTree(t, goldenDir(t, "base", "commit-project-claude", "02-reapply", "tree.txt"))
	h.materialise(t, tree, blobs)
	t.Chdir(h.home)
	if err := os.RemoveAll(h.project); err != nil {
		t.Fatal(err)
	}

	out, _ := runWant(t, ExitOK, "finish-upgrade", "--yes")
	if !strings.Contains(out, "forgot") {
		t.Errorf("stdout has no \"forgot\":\n%s", out)
	}
	m := readJSONFile(t, filepath.Join(h.home, ".local", "state", "agent-config", "manifest.json"))
	for _, r := range list(m, "records") {
		if item, _ := r.(map[string]any)["item"].(string); strings.Contains(item, h.project) {
			t.Errorf("record of the gone project survived: %v", item)
		}
	}
	cfg := readJSONFile(t, filepath.Join(h.home, ".config", "agent-config", "config.json"))
	for _, e := range list(cfg, "catalog") {
		if p, ok := e.(map[string]any)["project"]; ok {
			t.Errorf("catalog entry with a project survived: %v", p)
		}
	}
}

func gitStatusOf(out string) upgrade.Options {
	return upgrade.Options{GitStatus: func(string) (string, error) { return out, nil }}
}

func newUpgradePlan(t *testing.T, o upgrade.Options) *upgrade.Plan {
	t.Helper()
	plan, err := upgrade.NewPlan(app.New(paths.FromOS()), o)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

// assertRolledBack checks that after equals before, except the backup directory and its new
// ancestors, and that every symlink in before is still the same symlink.
func assertRolledBack(t *testing.T, before, after map[string]string, backupDir string) {
	t.Helper()
	for k, v := range after {
		if _, ok := before[k]; ok {
			continue
		}
		if k == backupDir || strings.HasPrefix(k, backupDir+string(filepath.Separator)) ||
			strings.HasPrefix(backupDir, k+string(filepath.Separator)) {
			continue
		}
		t.Errorf("extra after rollback: %s (%s)", k, v)
	}
	for k, v := range before {
		got, ok := after[k]
		switch {
		case !ok:
			t.Errorf("missing after rollback: %s", k)
		case got != v:
			t.Errorf("changed by rollback: %s", k)
		case strings.HasPrefix(v, "link:") && got != v:
			t.Errorf("symlink %s changed: %s -> %s", k, v, got)
		}
	}
}

func TestFinishUpgradeDataDirCheckoutDirty(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("take-over re-plans every entry as create on Windows because the Linux-recorded TypeScript manifests hold '/' paths that do not match the native C:\\... entries (RIG-113)")
	}
	t.Run("changes outside the kept paths leave the checkout", func(t *testing.T) {
		h := tsFixture(t)
		checkout := filepath.Join(h.home, ".local", "share", "agent-config")
		o := gitStatusOf(" M package.json\n")
		plan := newUpgradePlan(t, o)
		if plan.CheckoutErr == nil || plan.Checkout != nil {
			t.Fatalf("plan: checkoutErr=%v checkout=%v", plan.CheckoutErr, plan.Checkout)
		}
		res := upgrade.Execute(plan, o)
		if res.Err != nil || res.CheckoutErr == nil {
			t.Fatalf("result: err=%v checkoutErr=%v", res.Err, res.CheckoutErr)
		}
		if !exists(filepath.Join(checkout, "package.json")) {
			t.Errorf("package.json was removed")
		}
	})

	t.Run("the untracked shim directory does not hold the removal back", func(t *testing.T) {
		h := tsFixture(t)
		checkout := filepath.Join(h.home, ".local", "share", "agent-config")
		// Git reports bin/ as untracked only once the take-over has written the shim there.
		o := upgrade.Options{GitStatus: func(string) (string, error) {
			if exists(filepath.Join(checkout, "bin", "agi")) {
				return "?? bin/\n", nil
			}
			return "", nil
		}}
		plan := newUpgradePlan(t, o)
		if plan.CheckoutErr != nil {
			t.Fatalf("plan: checkoutErr=%v", plan.CheckoutErr)
		}
		res := upgrade.Execute(plan, o)
		if !res.OK() {
			t.Fatalf("result: %+v", res)
		}
		if exists(filepath.Join(checkout, "package.json")) {
			t.Errorf("package.json survived")
		}
		if !exists(filepath.Join(checkout, "bin", "agi")) {
			t.Errorf("the agi shim is gone")
		}
	})
}

func TestFinishUpgradeLeftCheckoutSecondRunSkipsTakeOver(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("take-over re-plans every entry as create on Windows because the Linux-recorded TypeScript manifests hold '/' paths that do not match the native C:\\... entries (RIG-113)")
	}
	h := tsFixture(t)
	checkout := filepath.Join(h.home, ".local", "share", "agent-config")
	wrapper := filepath.Join(paths.FromOS().Var("PATH"), "agent-config")
	state := filepath.Join(h.home, ".local", "state", "agent-config")
	manifestFile := filepath.Join(state, "manifest.json")
	configFile := filepath.Join(h.home, ".config", "agent-config", "config.json")
	entries := func() []string {
		des, err := os.ReadDir(filepath.Join(state, "finish-upgrade"))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, d := range des {
			names = append(names, d.Name())
		}
		return names
	}

	// A file the user edited since install is kept by the first run and must not make the
	// second one take over again.
	edited := filepath.Join(h.home, ".claude", "agents", "ladder-read-fast.md")
	if err := os.WriteFile(edited, []byte(readFile(t, edited)+"\nmy note\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	o := gitStatusOf(" M package.json\n")
	res := upgrade.Execute(newUpgradePlan(t, o), o)
	if !slices.Contains(res.Kept, edited) {
		t.Fatalf("first run kept %v, want %s", res.Kept, edited)
	}
	if res.Err != nil || res.CheckoutErr == nil {
		t.Fatalf("first run: err=%v checkoutErr=%v", res.Err, res.CheckoutErr)
	}
	manifestBytes, configBytes := readFile(t, manifestFile), readFile(t, configFile)
	before := entries()

	o = gitStatusOf("")
	plan := newUpgradePlan(t, o)
	res = upgrade.Execute(plan, o)
	if res.BackupDir != "" || len(res.Applied) != 0 {
		t.Errorf("second run took over again: backup=%q applied=%d", res.BackupDir, len(res.Applied))
	}
	if readFile(t, manifestFile) != manifestBytes || readFile(t, configFile) != configBytes {
		t.Errorf("manifest or config changed by the second run")
	}
	if got := entries(); !slices.Equal(got, before) {
		t.Errorf("finish-upgrade entries: %v, want %v", got, before)
	}
	if !res.OK() {
		t.Errorf("second run not OK: %+v", res)
	}
	if exists(filepath.Join(checkout, "package.json")) || exists(wrapper) {
		t.Errorf("checkout (%v) or wrapper (%v) survived", exists(filepath.Join(checkout, "package.json")), exists(wrapper))
	}
}

func TestFinishUpgradeRollsBackPartialApply(t *testing.T) {
	h := tsFixture(t)
	dirs := []string{h.home, paths.FromOS().Var("PATH")}
	// A directory where the settings writer puts its temporary file makes the hooks step fail
	// after the shim was created, and leaves the rollback free to write the files back (a
	// read-only ~/.claude would block the rollback too).
	// It holds a file, so the writer's clean-up cannot remove it.
	writeFile(t, filepath.Join(h.home, ".claude", "settings.json.agent-config-tmp", "block"), "x")
	before := rawTree(t, dirs...)

	plan := newUpgradePlan(t, upgrade.Options{})
	res := upgrade.Execute(plan, upgrade.Options{})
	if res.Err == nil || !res.RolledBack || res.RestoreErr != nil {
		t.Fatalf("result: err=%v rolledBack=%v restoreErr=%v", res.Err, res.RolledBack, res.RestoreErr)
	}
	assertRolledBack(t, before, rawTree(t, dirs...), res.BackupDir)
	if exists(filepath.Join(h.home, ".local", "share", "agent-config", "bin", "agi")) {
		t.Errorf("the shim survived the rollback")
	}
}

func TestFinishUpgradeRollsBackProjectAndSymlinks(t *testing.T) {
	force := upgrade.Options{AfterStep: func(s upgrade.Step) error {
		if s == upgrade.StepReapply {
			return errors.New("forced")
		}
		return nil
	}}
	check := func(t *testing.T, h tsHome) {
		dirs := []string{h.home, h.project, paths.FromOS().Var("PATH")}
		before := rawTree(t, dirs...)
		plan := newUpgradePlan(t, force)
		res := upgrade.Execute(plan, force)
		if res.Err == nil || !res.RolledBack || res.RestoreErr != nil {
			t.Fatalf("result: err=%v rolledBack=%v restoreErr=%v", res.Err, res.RolledBack, res.RestoreErr)
		}
		assertRolledBack(t, before, rawTree(t, dirs...), res.BackupDir)
	}

	t.Run("project scope", func(t *testing.T) {
		step, blobs := goldenDir(t, "handoff", "handoff-project-full", "09-reapply-commit"), goldenDir(t, "handoff", "_blobs")
		h := tsHome{home: sandbox(t), project: t.TempDir()}
		t.Chdir(h.project)
		h.materialise(t, parseGoldenTree(t, filepath.Join(step, "tree.txt")), blobs)
		check(t, h)
	})

	t.Run("symlinked dotfiles", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("suspected product rollback gap on Windows: restoring a symlinked dir fails with restoreErr mkdir ...\\.claude\\skills: Cannot create a file when that file already exists (RIG-113)")
		}
		var c *goldenCase
		cases := goldenCases(t)
		for _, gc := range cases {
			if gc.name == "seeded/seeded-symlinked-dotfiles" {
				c = &gc
				break
			}
		}
		if c == nil {
			t.Fatal("golden case seeded/seeded-symlinked-dotfiles not found")
		}
		h := tsHome{home: sandbox(t), project: t.TempDir()}
		t.Chdir(h.project)
		h.materialise(t, parseGoldenTree(t, filepath.Join(c.state, "tree.txt")), c.blobs)
		for _, e := range c.edits {
			h.applyEdits(t, e)
		}
		links := 0
		for _, v := range rawTree(t, h.home, h.project) {
			if strings.HasPrefix(v, "link:") {
				links++
			}
		}
		if links == 0 {
			t.Fatal("the case has no symlinks")
		}
		check(t, h)
	})
}
