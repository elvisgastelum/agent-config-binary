// Package tshandoff is the shared half of the package-manager hand-off tests
// (Homebrew, AUR and Scoop). It builds a HOME holding a real TypeScript
// agent-config 0.26.x install, checks the post-install message of a package for
// its finish-upgrade command, and asserts what running that command must do:
// replace the TypeScript checkout and wrappers with the Go install, leave the
// TypeScript CLI working when it fails, and change nothing when run twice.
package tshandoff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// DefaultRepo and DefaultRef name the TypeScript agent-config install the
// scenarios start from.
const (
	DefaultRepo = "https://github.com/elvisgastelum/agent-config.git"
	DefaultRef  = "v0.26.0"
)

const cmdTimeout = 5 * time.Minute

// Clone clones repo into a temporary directory, checks out ref and returns the
// directory. Scenarios only read it.
func Clone(t testing.TB, repo, ref string) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"clone", "--quiet", repo, dir},
		{"-C", dir, "checkout", "--quiet", ref},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
		out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	return dir
}

// osVar returns a variable of the test process environment. Windows variable
// names are case-insensitive (PATH is usually spelled Path there).
func osVar(name string) string {
	for _, kv := range paths.FromOS().Environ() {
		k, v, _ := strings.Cut(kv, "=")
		if k == name || (runtime.GOOS == "windows" && strings.EqualFold(k, name)) {
			return v
		}
	}
	return ""
}

// HoldsAgentConfig reports whether dir has an agi, agent-config or model-ladder
// entry; on Windows also an agi.exe, agent-config.exe or model-ladder.exe.
func HoldsAgentConfig(dir string) bool {
	names := []string{"agi", "agent-config", "model-ladder"}
	if runtime.GOOS == "windows" {
		names = append(names, "agi.exe", "agent-config.exe", "model-ladder.exe")
	}
	for _, name := range names {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// gitBash is Git for Windows' bash, which runs the TypeScript install.sh and
// wrappers (sh scripts) on Windows, as tests/install-windows/handoff.ps1 does.
func gitBash(t testing.TB) string {
	t.Helper()
	p := filepath.Join(osVar("ProgramFiles"), "Git", "bin", "bash.exe")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("Git Bash not found at %s: %v", p, err)
	}
	return p
}

// bashPath is the Git Bash spelling of a Windows path: D:\a\b is /d/a/b.
func bashPath(p string) string {
	if len(p) >= 2 && p[1] == ':' {
		p = "/" + strings.ToLower(p[:1]) + p[2:]
	}
	return strings.ReplaceAll(p, "\\", "/")
}

// SanitizedPath returns the absolute entries of the system PATH that hold none
// of agi, agent-config and model-ladder. finish-upgrade, doctor and the hook
// shim look for agi and TypeScript wrappers in every PATH directory, so a
// directory holding any of them (such as the developer's own install) is left
// out: a scenario must never see, let alone take over, an install outside its HOME.
func SanitizedPath() []string {
	var out []string
	for _, entry := range filepath.SplitList(osVar("PATH")) {
		if filepath.IsAbs(entry) && !HoldsAgentConfig(entry) {
			out = append(out, entry)
		}
	}
	return out
}

// Scenario is one HOME with a real TypeScript install in it.
type Scenario struct {
	Home string
	Bin  string // bin dir of the TypeScript wrappers
	Data string // TypeScript checkout
	Env  []string

	t   testing.TB
	tmp string
	log strings.Builder
}

// NewScenario builds a HOME with a TypeScript install at ref from the clone of
// repo: user settings, the TypeScript install.sh, then model-ladder, commit,
// statusline and planning. PATH is Bin, pathDirs, then the sanitized system PATH.
func NewScenario(t testing.TB, clone, repo, ref string, pathDirs []string) *Scenario {
	t.Helper()
	home := t.TempDir()
	s := &Scenario{
		Home: home,
		Bin:  filepath.Join(home, ".local", "bin"),
		Data: filepath.Join(home, ".local", "share", "agent-config"),
		t:    t,
		tmp:  t.TempDir(),
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("command log:\n%s", s.log.String())
		}
	})
	dirs := append([]string{s.Bin}, pathDirs...)
	dirs = append(dirs, SanitizedPath()...)
	pathVar := "PATH=" + strings.Join(dirs, string(os.PathListSeparator))
	if runtime.GOOS == "windows" {
		// Like handoff.ps1: USERPROFILE is the temp profile and HOME its Git Bash
		// spelling. XDG_DATA_HOME is where the TypeScript checkout lives, so a
		// package that writes under XDG_DATA_HOME lands in the same place.
		s.Env = []string{
			"HOME=" + bashPath(s.Home),
			"USERPROFILE=" + s.Home,
			"XDG_DATA_HOME=" + filepath.Join(s.Home, ".local", "share"),
			"TMP=" + s.tmp,
			"TEMP=" + s.tmp,
			pathVar,
		}
		for _, name := range []string{"SystemRoot", "SystemDrive", "ComSpec", "PATHEXT", "windir", "ProgramFiles", "ProgramData", "ALLUSERSPROFILE"} {
			if v := osVar(name); v != "" {
				s.Env = append(s.Env, name+"="+v)
			}
		}
	} else {
		s.Env = []string{
			"HOME=" + s.Home,
			"TMPDIR=" + s.tmp,
			pathVar,
		}
	}

	s.write(".claude/settings.json", "{\n  \"theme\": \"dark\"\n}\n")
	s.write(".claude/CLAUDE.md", "# mine\n")

	installEnv := []string{
		"AGENT_CONFIG_REPO=" + repo,
		"AGENT_CONFIG_REF=" + ref,
		"AGENT_CONFIG_NO_RUN=1",
	}
	if runtime.GOOS == "windows" {
		// Git Bash reads XDG_DATA_HOME as a POSIX path.
		installEnv = append(installEnv, "XDG_DATA_HOME="+bashPath(filepath.Join(s.Home, ".local", "share")))
		s.MustRun(installEnv, gitBash(t), "-c", "bash '"+bashPath(filepath.Join(clone, "install.sh"))+"'")
		for _, item := range []string{"model-ladder", "commit", "statusline", "planning"} {
			s.MustRun(s.bashEnv(), gitBash(t), "-c", "$HOME/.local/bin/agent-config install "+item+" --yes --runtime claude")
		}
	} else {
		s.MustRun(installEnv, "bash", filepath.Join(clone, "install.sh"))
		ts := filepath.Join(s.Bin, "agent-config")
		for _, item := range []string{"model-ladder", "commit", "statusline", "planning"} {
			s.MustRun(nil, ts, "install", item, "--yes", "--runtime", "claude")
		}
	}

	for _, f := range s.SettingsFiles() {
		data := s.read(f)
		if !strings.Contains(data, "node ") || !strings.Contains(data, ".mjs") {
			t.Fatalf("%s has no `node ...mjs` hook commands after the TypeScript install:\n%s", f, data)
		}
	}
	if len(s.MjsFiles()) == 0 {
		t.Fatalf("no .mjs hooks in %s after the TypeScript install", s.HooksDir())
	}
	return s
}

// bashEnv is the extra environment of a Git Bash command on Windows.
func (s *Scenario) bashEnv() []string {
	return []string{"XDG_DATA_HOME=" + bashPath(filepath.Join(s.Home, ".local", "share"))}
}

// HooksDir is the folder the TypeScript CLI puts its .mjs hooks in.
func (s *Scenario) HooksDir() string {
	return filepath.Join(s.Home, ".claude", "hooks", "agent-config")
}

// SettingsFiles lists the Claude settings files of the scenario.
func (s *Scenario) SettingsFiles() []string {
	return []string{filepath.Join(s.Home, ".claude", "settings.json")}
}

// MjsFiles lists the .mjs hooks in the hooks folder.
func (s *Scenario) MjsFiles() []string {
	files, err := filepath.Glob(filepath.Join(s.HooksDir(), "*.mjs"))
	if err != nil {
		s.t.Fatal(err)
	}
	return files
}

func (s *Scenario) write(rel, content string) {
	s.t.Helper()
	path := filepath.Join(s.Home, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func (s *Scenario) read(path string) string {
	s.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// lookPath resolves a bare command name through the PATH of the scenario Env,
// since exec resolves it through the PATH of the test process.
func (s *Scenario) lookPath(env []string, name string) string {
	if strings.ContainsRune(name, filepath.Separator) {
		return name
	}
	pathVar := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			pathVar = v
		}
	}
	for _, dir := range filepath.SplitList(pathVar) {
		if runtime.GOOS == "windows" {
			// Only runnable extensions: a Scoop shims directory also holds an
			// extensionless sh shim for Git Bash that exec cannot run.
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				candidate := filepath.Join(dir, name+ext)
				if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
					return candidate
				}
			}
			continue
		}
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	return name
}

// Run runs a command in the scenario Env plus extraEnv, logs its combined
// output, and returns it with the exit code. A bare name is looked up on the
// scenario PATH.
func (s *Scenario) Run(extraEnv []string, name string, args ...string) (string, int) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	env := append(append([]string{}, s.Env...), extraEnv...)
	cmd := exec.CommandContext(ctx, s.lookPath(env, name), args...)
	cmd.Dir = s.Home
	cmd.Env = env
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

// MustRun is Run that fails the test on a non-zero exit.
func (s *Scenario) MustRun(extraEnv []string, name string, args ...string) string {
	s.t.Helper()
	out, code := s.Run(extraEnv, name, args...)
	if code != 0 {
		s.t.Fatalf("%s %s: exit %d\n%s", name, strings.Join(args, " "), code, out)
	}
	return out
}

// Snapshot records every file (its content) and symlink (-> target) under
// Home, except the scenario TMPDIR when it is inside Home.
func (s *Scenario) Snapshot() map[string]string {
	s.t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(s.Home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == s.tmp && d.IsDir() {
			return filepath.SkipDir
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			files[path] = "-> " + target
		case d.Type().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = string(data)
		}
		return nil
	})
	if err != nil {
		s.t.Fatalf("snapshot %s: %v", s.Home, err)
	}
	return files
}

// AssertSame fails the test, listing the differing paths, when after differs from before.
func (s *Scenario) AssertSame(t testing.TB, before, after map[string]string, what string) {
	t.Helper()
	keys := slices.Sorted(maps.Keys(before))
	for _, k := range slices.Sorted(maps.Keys(after)) {
		if _, ok := before[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, path := range keys {
		b, inBefore := before[path]
		a, inAfter := after[path]
		switch {
		case !inAfter:
			t.Errorf("%s: %s was removed", what, path)
		case !inBefore:
			t.Errorf("%s: %s was added", what, path)
		case a != b:
			t.Errorf("%s: %s changed", what, path)
		}
	}
}

func (s *Scenario) assertGone(t testing.TB, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s still exists (err %v)", path, err)
	}
}

func (s *Scenario) assertPresent(t testing.TB, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("%s is gone: %v", path, err)
	}
}

// AssertTakenOver fails the test unless the TypeScript checkout, wrappers and
// .mjs hooks are gone and the settings no longer call node, and agi (the
// package's binary) is still there.
func (s *Scenario) AssertTakenOver(t testing.TB, agi string) {
	t.Helper()
	s.assertGone(t, filepath.Join(s.Data, "dist", "cli.mjs"))
	s.assertGone(t, filepath.Join(s.Data, ".git"))
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		s.assertGone(t, filepath.Join(s.Bin, name))
	}
	for _, f := range s.SettingsFiles() {
		if data := s.read(f); strings.Contains(data, "node ") || strings.Contains(data, ".mjs") {
			t.Errorf("%s still has node/.mjs hook commands:\n%s", f, data)
		}
	}
	if left := s.MjsFiles(); len(left) != 0 {
		t.Errorf(".mjs hooks left behind: %v", left)
	}
	s.assertPresent(t, agi)
}

// AssertTSIntact fails the test unless the TypeScript install is whole and
// `agent-config --version` still reports 0.26.x.
func (s *Scenario) AssertTSIntact(t testing.TB) {
	t.Helper()
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		s.assertPresent(t, filepath.Join(s.Bin, name))
	}
	s.assertPresent(t, filepath.Join(s.Data, "dist", "cli.mjs"))
	s.assertPresent(t, filepath.Join(s.Data, ".git"))
	var out string
	var code int
	if runtime.GOOS == "windows" {
		// The wrapper is a sh script: run it through Git Bash.
		out, code = s.Run(s.bashEnv(), gitBash(t), "-c", "$HOME/.local/bin/agent-config --version")
	} else {
		out, code = s.Run(nil, "agent-config", "--version")
	}
	if code != 0 || !strings.Contains(out, "0.26") {
		t.Errorf("agent-config --version = %q (exit %d), want the TypeScript 0.26.x version", strings.TrimSpace(out), code)
	}
}

// finishUpgrade matches an absolute agi path directly followed by whitespace
// and finish-upgrade: unix /.../agi, or Windows C:\...\agi.exe or ...\agi.
var finishUpgrade = regexp.MustCompile("(?:^|[\\s'\"`(])((?:[A-Za-z]:[\\\\/]|/)(?:[^\\s'\"`]*[\\\\/])?agi(?:\\.exe)?)['\"`]?\\s+finish-upgrade")

// FinishUpgradeCommand finds the absolute agi path of a `<agi> finish-upgrade`
// command in a post-install message. A relative `agi finish-upgrade` is not ok.
func FinishUpgradeCommand(msg string) (string, bool) {
	m := finishUpgrade.FindStringSubmatch(msg)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// CheckMessage checks the finish-upgrade command of a post-install message
// against wantAgi and returns the path to run. A package without the message
// yet (RIG-75) is logged and runs wantAgi.
func CheckMessage(t testing.TB, out, wantAgi string) string {
	t.Helper()
	got, ok := FinishUpgradeCommand(out)
	if !ok {
		t.Logf("no finish-upgrade post-install message yet (added by RIG-75); using %s", wantAgi)
		return wantAgi
	}
	if !samePath(got, wantAgi) {
		t.Errorf("post-install message runs %s finish-upgrade, want %s", got, wantAgi)
	}
	return got
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func hashFile(t testing.TB, path string) [sha256.Size]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return sha256.Sum256(data)
}

// CheckHandoff runs the finish-upgrade flow of a package whose agi is at the
// absolute path agi and reports version, on two fresh scenarios from
// newScenario: a forced failure that must leave the TypeScript CLI working,
// then a success that must take the install over and be repeatable.
func CheckHandoff(t testing.TB, agi, version string, newScenario func() *Scenario) {
	t.Helper()
	agiSum := hashFile(t, agi)
	assertAgiUnchanged := func() {
		t.Helper()
		if hashFile(t, agi) != agiSum {
			t.Errorf("%s changed during finish-upgrade", agi)
		}
	}

	// Forced failure: finish-upgrade swaps the hooks, then fails removing the
	// .mjs files from a read-only folder, then rolls back.
	s := newScenario()
	// On Windows a read-only folder does not stop deletes, so settings.json is
	// made read-only instead (as handoff.ps1 does): the hook swap cannot replace it.
	lock, unlock := s.HooksDir(), s.HooksDir()
	lockMode, unlockMode := os.FileMode(0o555), os.FileMode(0o755)
	if runtime.GOOS == "windows" {
		lock = s.SettingsFiles()[0]
		unlock = lock
		lockMode, unlockMode = 0o444, 0o644
	}
	if err := os.Chmod(lock, lockMode); err != nil {
		t.Fatal(err)
	}
	// Registered after the TempDir cleanup, so it runs before it.
	t.Cleanup(func() { _ = os.Chmod(unlock, unlockMode) })
	mjs := s.MjsFiles()
	keep := map[string]string{}
	for _, f := range s.SettingsFiles() {
		keep[f] = s.read(f)
	}
	out, code := s.Run(nil, agi, "finish-upgrade", "--yes")
	if code == 0 {
		t.Errorf("forced-failure finish-upgrade exit 0, want failure\n%s", out)
	}
	if err := os.Chmod(unlock, unlockMode); err != nil {
		t.Fatal(err)
	}
	for _, f := range s.SettingsFiles() {
		if got := s.read(f); got != keep[f] {
			t.Errorf("%s changed after the failed finish-upgrade:\n got %q\nwant %q", f, got, keep[f])
		}
	}
	for _, f := range mjs {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("hook %s is gone after the failed finish-upgrade: %v", f, err)
		}
	}
	s.AssertTSIntact(t)
	assertAgiUnchanged()

	// Success, then a second run that changes nothing.
	s = newScenario()
	if out, code := s.Run(nil, agi, "finish-upgrade", "--yes"); code != 0 {
		t.Fatalf("finish-upgrade exit %d\n%s", code, out)
	}
	s.AssertTakenOver(t, agi)
	if got := strings.TrimSpace(s.MustRun(nil, "agi", "--version")); !strings.Contains(got, version) {
		t.Errorf("agi --version = %q, want it to contain %q", got, version)
	}
	if out, code := s.Run(nil, agi, "doctor"); code != 0 {
		t.Errorf("agi doctor exit %d\n%s", code, out)
	}
	before := s.Snapshot()
	if out, code := s.Run(nil, agi, "finish-upgrade", "--yes"); code != 0 {
		t.Errorf("second finish-upgrade exit %d\n%s", code, out)
	}
	s.AssertSame(t, before, s.Snapshot(), "second finish-upgrade")
	assertAgiUnchanged()
}
