// Package handoff_test takes over a real TypeScript agent-config install with
// the Go install.sh one-liner, against the GoReleaser snapshot in dist/.
package handoff_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/tools/releaseserver"
)

// The repository reads no environment outside internal/paths, so the handoff
// test is opted in and configured with test flags instead.
//
// runHandoff opts in to the handoff tests: they clone the TypeScript CLI and
// run its real installer, so a plain `go test ./...` never runs them.
var runHandoff = flag.Bool("handoff", false, "take over a real TypeScript agent-config install with the Go installer (clones the TypeScript repo)")

var tsRef = flag.String("ts-ref", "v0.26.0", "TypeScript agent-config git ref to install")

var tsRepo = flag.String("ts-repo", "https://github.com/elvisgastelum/agent-config.git", "TypeScript agent-config repository (URL or local path)")

var distFlag = flag.String("dist", repoPath("dist"), "GoReleaser snapshot dist directory")

const cmdTimeout = 5 * time.Minute

func repoPath(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", ".."}, parts...)...)
}

// The TypeScript repo is cloned once per package; scenarios only read it.
var (
	cloneOnce sync.Once
	cloneDir  string
	cloneErr  error
)

// TestMain removes the shared TypeScript clone after the run.
func TestMain(m *testing.M) {
	code := m.Run()
	if cloneDir != "" {
		_ = os.RemoveAll(cloneDir)
	}
	os.Exit(code)
}

// requireHandoff skips where the test cannot or should not run, and fails when
// it is opted in but the machine cannot run it.
func requireHandoff(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh does not run on windows")
	}
	if !*runHandoff {
		t.Skip("pass -handoff to take over a real TypeScript agent-config install (clones the TypeScript repo)")
	}
	if os.Geteuid() == 0 {
		t.Skip("running as root: read-only folders do not block writes")
	}
	for _, tool := range []string{"node", "git", "curl", "sh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Fatalf("-handoff is set but %s is not on PATH", tool)
		}
	}
	if _, err := os.Stat(filepath.Join(*distFlag, "checksums.txt")); err != nil {
		t.Fatalf("-handoff is set but the dist has no checksums.txt: run `goreleaser release --snapshot --clean --skip=sign` first (%v)", err)
	}
}

// tsClone returns the shared checkout of the TypeScript repo at -ts-ref.
func tsClone(t *testing.T) string {
	t.Helper()
	cloneOnce.Do(func() {
		dir, err := os.MkdirTemp("", "handoff-ts-")
		if err != nil {
			cloneErr = err
			return
		}
		cloneDir = dir
		for _, args := range [][]string{
			{"clone", "--quiet", *tsRepo, dir},
			{"-C", dir, "checkout", "--quiet", *tsRef},
		} {
			ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
			out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
			cancel()
			if err != nil {
				cloneErr = errors.New("git " + strings.Join(args, " ") + ": " + err.Error() + "\n" + string(out))
				return
			}
		}
	})
	if cloneErr != nil {
		t.Fatalf("clone TypeScript repo: %v", cloneErr)
	}
	return cloneDir
}

// scenario is one HOME with a real TypeScript install in it.
type scenario struct {
	t       *testing.T
	home    string
	bin     string // bin dir shared by the TypeScript and Go installs
	data    string // TypeScript checkout (AGENT_CONFIG_HOME)
	env     []string
	version string // snapshot version the Go install must report
	before  map[string][]byte
	log     strings.Builder
}

// newScenario builds a HOME, installs every item with the TypeScript CLI at
// user scope plus one project, and makes a user edit to a skill.
func newScenario(t *testing.T, custom bool) *scenario {
	t.Helper()
	requireHandoff(t)
	clone := tsClone(t)
	srv := releaseserver.StartT(t, releaseserver.Options{Dir: *distFlag})

	s := &scenario{t: t, home: t.TempDir(), version: srv.Release.Version}
	s.bin = filepath.Join(s.home, ".local", "bin")
	s.data = filepath.Join(s.home, ".local", "share", "agent-config")
	var extra []string
	if custom {
		s.bin = filepath.Join(s.home, "custom", "bin")
		s.data = filepath.Join(s.home, "custom", "ts-home")
		extra = []string{"AGENT_CONFIG_HOME=" + s.data, "AGENT_CONFIG_BIN_DIR=" + s.bin}
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("command log:\n%s", s.log.String())
		}
	})

	// finish-upgrade, doctor and the hook shim look for agi and TypeScript wrappers in every PATH
	// directory, so a directory holding any of them (such as the developer's own install) is left
	// out: the scenario must never see, let alone take over, an install outside its HOME.
	var sysPath []string
	for _, entry := range filepath.SplitList(paths.FromOS().Var("PATH")) {
		if filepath.IsAbs(entry) && !holdsAgentConfig(entry) {
			sysPath = append(sysPath, entry)
		}
	}
	s.env = append([]string{
		"HOME=" + s.home,
		"TMPDIR=" + t.TempDir(),
		"PATH=" + s.bin + string(os.PathListSeparator) + strings.Join(sysPath, string(os.PathListSeparator)),
		"AGI_RELEASE_BASE_URL=" + srv.URL,
	}, extra...)

	s.write(".claude/settings.json", "{\n  \"theme\": \"dark\"\n}\n")
	s.write(".claude/CLAUDE.md", "# mine\n")
	// Settings files are written back in their canonical two-space form, as TypeScript does.
	s.write("proj/.claude/settings.json", "{\n  \"x\": 1\n}\n")
	s.before = s.snapshot()

	installEnv := append([]string{
		"AGENT_CONFIG_REPO=" + *tsRepo,
		"AGENT_CONFIG_REF=" + *tsRef,
		"AGENT_CONFIG_NO_RUN=1",
	}, extra...)
	s.mustRun(installEnv, "bash", filepath.Join(clone, "install.sh"))

	ts := filepath.Join(s.bin, "agent-config")
	items := []string{"model-ladder", "commit", "continue", "brief", "planning", "t3-code-integration", "figma-source-of-truth", "statusline", "bypass-permissions", "fix-claude-code-permissions"}
	for _, item := range items {
		s.mustRun(nil, ts, "install", item, "--yes", "--runtime", "claude")
	}
	s.mustRun(nil, ts, "install", "kaneo", "--yes", "--runtime", "claude", "--url", "https://kaneo.example.com")
	s.mustRun(nil, ts, "install", "commit", "--yes", "--runtime", "claude", "--project", filepath.Join(s.home, "proj"))

	for _, f := range s.settingsFiles() {
		data := s.read(f)
		if !strings.Contains(data, "node ") || !strings.Contains(data, ".mjs") {
			t.Fatalf("%s has no `node ...mjs` hook commands after the TypeScript install:\n%s", f, data)
		}
	}
	if len(s.mjsFiles()) == 0 {
		t.Fatalf("no .mjs hooks in %s after the TypeScript install", s.hooksDir())
	}

	skill := filepath.Join(s.home, ".claude", "skills", "commit", "SKILL.md")
	fh, err := os.OpenFile(skill, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open skill: %v", err)
	}
	if _, err := fh.WriteString("# user edit\n"); err != nil {
		t.Fatalf("edit skill: %v", err)
	}
	if err := fh.Close(); err != nil {
		t.Fatal(err)
	}
	return s
}

// holdsAgentConfig reports whether dir has an agi, agent-config or model-ladder entry.
func holdsAgentConfig(dir string) bool {
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func (s *scenario) hooksDir() string {
	return filepath.Join(s.home, ".claude", "hooks", "agent-config")
}

func (s *scenario) settingsFiles() []string {
	return []string{
		filepath.Join(s.home, ".claude", "settings.json"),
		filepath.Join(s.home, "proj", ".claude", "settings.json"),
	}
}

func (s *scenario) mjsFiles() []string {
	files, err := filepath.Glob(filepath.Join(s.hooksDir(), "*.mjs"))
	if err != nil {
		s.t.Fatal(err)
	}
	return files
}

func (s *scenario) write(rel, content string) {
	s.t.Helper()
	path := filepath.Join(s.home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *scenario) read(path string) string {
	s.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// snapshot records every regular file under HOME.
func (s *scenario) snapshot() map[string][]byte {
	s.t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(s.home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = data
		}
		return nil
	})
	if err != nil {
		s.t.Fatalf("snapshot %s: %v", s.home, err)
	}
	return files
}

// run runs a command in the scenario environment plus extra, logs its combined
// output, and returns it with the exit code.
func (s *scenario) run(extra []string, name string, args ...string) (string, int) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = s.home
	cmd.Env = append(append([]string{}, s.env...), extra...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		code = exitErr.ExitCode()
	default:
		s.t.Fatalf("run %s: %v", name, err)
	}
	s.log.WriteString("$ " + name + " " + strings.Join(args, " ") + "\n" + buf.String() + "\n")
	return buf.String(), code
}

func (s *scenario) mustRun(extra []string, name string, args ...string) string {
	s.t.Helper()
	out, code := s.run(extra, name, args...)
	if code != 0 {
		s.t.Fatalf("%s %s: exit %d\n%s", name, strings.Join(args, " "), code, out)
	}
	return out
}

// goOneLiner runs the Go install.sh one-liner for the snapshot (a pre-release).
func (s *scenario) goOneLiner() (string, int) {
	s.t.Helper()
	script, err := filepath.Abs(repoPath("install.sh"))
	if err != nil {
		s.t.Fatal(err)
	}
	return s.run(nil, "sh", "-c", `curl -fsSL "file://`+script+`" | sh -s -- --pre`)
}

func (s *scenario) assertSame(want map[string][]byte) {
	s.t.Helper()
	for _, path := range slices.Sorted(maps.Keys(want)) {
		got, err := os.ReadFile(path)
		if err != nil {
			s.t.Errorf("read %s: %v", path, err)
			continue
		}
		if !bytes.Equal(got, want[path]) {
			s.t.Errorf("%s changed:\n got %q\nwant %q", path, got, want[path])
		}
	}
}

func (s *scenario) assertGone(path string) {
	s.t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		s.t.Errorf("%s still exists (err %v)", path, err)
	}
}

func (s *scenario) assertSymlinkTo(name, target string) {
	s.t.Helper()
	got, err := os.Readlink(filepath.Join(s.bin, name))
	if err != nil || filepath.Base(got) != target {
		s.t.Errorf("%s: link target %q (err %v), want %s", name, got, err, target)
	}
}

func testHandoff(t *testing.T, custom bool) {
	s := newScenario(t, custom)

	out, code := s.goOneLiner()
	if code != 0 {
		t.Fatalf("Go one-liner exit %d\n%s", code, out)
	}

	for _, f := range s.settingsFiles() {
		data := s.read(f)
		if strings.Contains(data, "node ") || strings.Contains(data, ".mjs") {
			t.Errorf("%s still has node/.mjs hook commands:\n%s", f, data)
		}
	}
	if left := s.mjsFiles(); len(left) != 0 {
		t.Errorf(".mjs hooks left behind: %v", left)
	}

	if custom {
		s.assertGone(s.data)
	} else {
		s.assertGone(filepath.Join(s.data, "dist", "cli.mjs"))
		s.assertGone(filepath.Join(s.data, ".git"))
	}

	agi := filepath.Join(s.bin, "agi")
	if info, err := os.Lstat(agi); err != nil || !info.Mode().IsRegular() {
		t.Errorf("agi is not a regular file (info %v, err %v)", info, err)
	}
	s.assertSymlinkTo("agent-config", "agi")
	s.assertSymlinkTo("model-ladder", "agi")

	if got := strings.TrimSpace(s.mustRun(nil, agi, "--version")); !strings.Contains(got, s.version) {
		t.Errorf("agi --version = %q, want it to contain %q", got, s.version)
	}
	out, code = s.run(nil, agi, "doctor")
	t.Logf("agi doctor:\n%s", out)
	if code != 0 {
		t.Errorf("agi doctor exit %d", code)
	}

	if out, code := s.run(nil, agi, "uninstall", "--yes"); code != 3 {
		t.Errorf("agi uninstall --yes exit %d, want 3 (edited files kept)\n%s", code, out)
	}
	s.assertSame(s.before)
	skill := filepath.Join(s.home, ".claude", "skills", "commit", "SKILL.md")
	if got := s.read(skill); !strings.HasSuffix(got, "# user edit\n") {
		t.Errorf("%s lost the user edit:\n%s", skill, got)
	}
}

func TestHandoffDefaultFolders(t *testing.T) { testHandoff(t, false) }

func TestHandoffCustomFolders(t *testing.T) { testHandoff(t, true) }

// finish-upgrade swaps the hooks, then fails removing the .mjs files from a
// read-only folder, then rolls back.
func TestHandoffForcedFailureAfterHookSwap(t *testing.T) {
	s := newScenario(t, false)

	hooks := s.hooksDir()
	if err := os.Chmod(hooks, 0o555); err != nil {
		t.Fatal(err)
	}
	// Registered after the TempDir cleanup, so it runs before it.
	t.Cleanup(func() { _ = os.Chmod(hooks, 0o755) })

	keep := map[string][]byte{}
	for _, f := range s.settingsFiles() {
		keep[f] = []byte(s.read(f))
	}
	mjs := s.mjsFiles()
	for _, name := range []string{"agent-config", "model-ladder"} {
		path := filepath.Join(s.bin, name)
		keep[path] = []byte(s.read(path))
	}

	out, code := s.goOneLiner()
	if code == 0 {
		t.Fatalf("Go one-liner exit 0, want failure\n%s", out)
	}
	if !strings.Contains(out, "finish-upgrade failed") {
		t.Errorf("output lacks %q:\n%s", "finish-upgrade failed", out)
	}

	if err := os.Chmod(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	s.assertSame(keep)
	for _, f := range s.settingsFiles() {
		if data := s.read(f); !strings.Contains(data, ".mjs") {
			t.Errorf("%s no longer calls the .mjs hooks:\n%s", f, data)
		}
	}
	for _, f := range mjs {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("hook %s is gone: %v", f, err)
		}
	}
	s.assertSymlinkTo("agi", "agent-config")
	s.assertGone(filepath.Join(s.bin, "agi.receipt.json"))

	got := strings.TrimSpace(s.mustRun(nil, filepath.Join(s.bin, "agent-config"), "--version"))
	if !strings.Contains(got, "0.26") {
		t.Errorf("agent-config --version = %q, want the TypeScript 0.26.x version", got)
	}
}
