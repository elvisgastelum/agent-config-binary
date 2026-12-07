package tuimacfix_test

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/macfix"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
	tuimacfix "github.com/elvisgastelum/agent-config/internal/tui/macfix"

	_ "github.com/elvisgastelum/agent-config/internal/items/continue"
)

const (
	password   = "Pa55-w0rd!zq"
	fakeBinary = "fake/bin/claude"
	helpMarker = "show or hide this help"
)

func bullets(n int) string { return strings.Repeat("•", n) }

// seedSaved saves a config with one continue entry for codex and applies it.
func seedSaved(t testing.TB, a *app.App) {
	t.Helper()
	cfg := config.Default()
	cfg.Catalog = []config.Entry{{Item: "continue", Runtimes: []tiers.Runtime{tiers.Codex}}}
	plan, err := a.BuildPlan(cfg, []string{catalog.EntryKey("continue", "")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Apply(cfg, plan); err != nil {
		t.Fatal(err)
	}
}

type call struct {
	cmd   string
	args  []string
	input *string
}

// fakeMac is a minimal Mac recording every Run: the launch hangs until sudo succeeds, unless
// it starts healed.
type fakeMac struct {
	mu     sync.Mutex
	calls  []call
	healed bool
	built  int
}

func (m *fakeMac) Run(cmd string, args []string, o macfix.RunOptions) macfix.RunResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, call{cmd, args, o.Input})
	zero := 0
	ok := func(out, errOut string) macfix.RunResult {
		return macfix.RunResult{Status: &zero, Stdout: out, Stderr: errOut}
	}
	switch {
	case cmd == "zsh":
		return ok(fakeBinary+"\n", "")
	case cmd == "codesign" && args[0] == "-dv":
		return ok("", "TeamIdentifier="+macfix.AnthropicTeamID+"\n")
	case cmd == "pgrep":
		return ok("505\n", "")
	case cmd == "ps":
		return ok("00:23\n", "")
	case cmd == "sudo":
		if len(args) > 0 && args[0] == "-n" {
			one := 1
			return macfix.RunResult{Status: &one, Stderr: "sudo: a password is required"}
		}
		m.healed = true
		return ok("", "")
	case cmd == fakeBinary:
		if m.healed {
			return ok("2.1.314 (Claude Code)\n", "")
		}
		return macfix.RunResult{TimedOut: true}
	}
	return ok("", "")
}
func (m *fakeMac) IsFile(p string) bool              { return p == fakeBinary }
func (m *fakeMac) Realpath(p string) (string, error) { return p, nil }
func (m *fakeMac) Home() string                      { return "home/user" }
func (m *fakeMac) Env(string) (string, bool)         { return "", false }
func (m *fakeMac) Sleep(time.Duration)               {}
func (m *fakeMac) all() []call {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]call(nil), m.calls...)
}
func (m *fakeMac) system() macfix.System { m.mu.Lock(); m.built++; m.mu.Unlock(); return m }
func (m *fakeMac) sudo() (out []call) {
	for _, c := range m.all() {
		if c.cmd == "sudo" {
			out = append(out, c)
		}
	}
	return out
}

// fakeSSH records Probe and Exec; Exec prints colored, CR-terminated output to the writer it
// was built with.
type fakeSSH struct {
	mu            sync.Mutex
	probes, execs []call
	built         int
}

func (s *fakeSSH) factory(stdout, _ io.Writer) macfix.SSH {
	s.mu.Lock()
	s.built++
	s.mu.Unlock()
	return sshView{s, stdout}
}

type sshView struct {
	s   *fakeSSH
	out io.Writer
}

func (v sshView) Probe(args []string) (macfix.RunResult, error) {
	v.s.mu.Lock()
	defer v.s.mu.Unlock()
	v.s.probes = append(v.s.probes, call{args: args})
	zero := 0
	return macfix.RunResult{Status: &zero, Stdout: "0.26.0\n"}, nil
}

func (v sshView) Exec(args []string, input *string) (macfix.RunResult, error) {
	v.s.mu.Lock()
	v.s.execs = append(v.s.execs, call{args: args, input: input})
	v.s.mu.Unlock()
	_, _ = io.WriteString(v.out, "\x1b[31mremote ok\x1b[0m\r\n")
	zero := 0
	return macfix.RunResult{Status: &zero}, nil
}

func (s *fakeSSH) snapshot() (probes, execs []call) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]call(nil), s.probes...), append([]call(nil), s.execs...)
}

// rig is one standalone flow over the fakes, with every byte of screen output kept.
type rig struct {
	t      *testing.T
	h      *apptest.Harness
	mac    *fakeMac
	ssh    *fakeSSH
	files  []string
	raw    bytes.Buffer
	before apptest.State
}

func start(t *testing.T, supported, accessible bool) *rig {
	t.Helper()
	r := &rig{t: t, mac: &fakeMac{}, ssh: &fakeSSH{}}
	deps := tuimacfix.Deps{
		System:    r.mac.system,
		Supported: supported,
		SSH:       r.ssh.factory,
		Hosts:     func() []string { return []string{"mini"} },
		PasswordFile: func(p string) (string, error) {
			r.files = append(r.files, p)
			return password, nil
		},
	}
	r.h = apptest.Start(t, apptest.Options{
		Accessible: accessible,
		Setup:      seedSaved,
		Start:      func(env *tuiapp.Env) tuiapp.Flow { return tuimacfix.New(env, deps, true) },
	})
	r.before = r.h.State()
	return r
}

func (r *rig) press(names ...string) { r.h.Press(names...) }

// typeChars sends each character as its own key.
func (r *rig) typeChars(s string) {
	for _, c := range s {
		r.h.Press(string(c))
	}
}

func (r *rig) backspace(n int) {
	for range n {
		r.h.TM.Send(tea.KeyMsg{Type: tea.KeyBackspace})
	}
}

// wait is WaitFor that also keeps the output it read.
func (r *rig) wait(texts ...string) {
	r.t.Helper()
	teatest.WaitFor(r.t, io.TeeReader(r.h.TM.Output(), &r.raw), func(b []byte) bool {
		for _, s := range texts {
			if !bytes.Contains(b, []byte(s)) {
				return false
			}
		}
		return true
	}, teatest.WithDuration(apptest.Timeout), teatest.WithCheckInterval(5*time.Millisecond))
}

// finish ends the app and returns the final model and what it prints after quit.
func (r *rig) finish() (*tuiapp.Model, string) {
	r.t.Helper()
	m := r.h.Finish()
	r.h.AssertUnchanged(r.before)
	rest, _ := io.ReadAll(r.h.TM.Output())
	r.raw.Write(rest)
	return m, r.h.AfterQuit()
}

func (r *rig) noCalls() {
	r.t.Helper()
	if c := r.mac.all(); len(c) != 0 {
		r.t.Errorf("mac calls = %v", c)
	}
	p, e := r.ssh.snapshot()
	if len(p)+len(e) != 0 || r.mac.built != 0 || r.ssh.built != 0 {
		r.t.Errorf("ssh calls = %v %v, built %d %d", p, e, r.mac.built, r.ssh.built)
	}
}

// noLeak fails when the password shows anywhere but the stdin of sudo -S or ssh.
func (r *rig) noLeak(model *tuiapp.Model, after string) {
	r.t.Helper()
	probes, execs := r.ssh.snapshot()
	for _, c := range append(append(r.mac.all(), probes...), execs...) {
		for _, a := range append([]string{c.cmd}, c.args...) {
			if strings.Contains(a, password) {
				r.t.Errorf("password in %s %q", c.cmd, c.args)
			}
		}
	}
	for _, c := range r.mac.all() {
		if c.input != nil && (c.cmd != "sudo" || c.args[0] != "-S") {
			r.t.Errorf("input to %s %q", c.cmd, c.args)
		}
	}
	for name, s := range map[string]string{
		"screen":    r.raw.String(),
		"afterQuit": after,
		"model":     fmt.Sprintf("%+v %#v", model, model),
		"results":   strings.Join(model.Env().Results(), "\n"),
	} {
		if strings.Contains(s, password) {
			r.t.Errorf("password leaked into the %s", name)
		}
	}
	// No file in the sandbox (home with its config and state, project, bin) holds it.
	err := filepath.WalkDir(r.h.Env.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(p)
		if err == nil && bytes.Contains(data, []byte(password)) {
			r.t.Errorf("password written to %s", p)
		}
		return err
	})
	if err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) wantSudoInput() {
	r.t.Helper()
	sudo := r.mac.sudo()
	if len(sudo) != 1 || sudo[0].input == nil || *sudo[0].input != password+"\n" {
		r.t.Fatalf("sudo calls = %+v", sudo)
	}
	if got := strings.Join(sudo[0].args, " "); got != "-S -p  killall syspolicyd" {
		r.t.Errorf("sudo args = %q", got)
	}
}

func TestStandaloneDiagnoseThisMac(t *testing.T) {
	r := start(t, true, false)
	r.mac.healed = true
	r.press("enter", "enter")
	r.wait("Claude Code launches.")
	r.press("enter")
	m, after := r.finish()
	if m.ExitCode() != 0 {
		t.Errorf("exit = %d", m.ExitCode())
	}
	if !strings.Contains(after, "Claude Code launches.\n") || !strings.HasSuffix(after, "Done.\n") {
		t.Errorf("after quit = %q", after)
	}
	if s := r.mac.sudo(); len(s) != 0 {
		t.Errorf("sudo calls = %v", s)
	}
	if len(r.mac.all()) == 0 {
		t.Error("diagnose ran nothing")
	}
}

func TestStandaloneDiagnoseReportsNotFixed(t *testing.T) {
	r := start(t, true, false)
	r.press("enter", "enter")
	r.wait("Not fixed")
	r.press("enter")
	m, after := r.finish()
	if m.ExitCode() != 0 || !strings.Contains(after, "Not fixed (exit 1).\n") || !strings.HasSuffix(after, "Done.\n") {
		t.Errorf("exit %d, after quit %q", m.ExitCode(), after)
	}
	if s := r.mac.sudo(); len(s) != 0 {
		t.Errorf("sudo calls = %v", s)
	}
}

func TestStandaloneFixTypedPassword(t *testing.T) {
	for name, typeIt := range map[string]func(r *rig, s string){
		"as runes":      func(r *rig, s string) { r.press(s) },
		"as characters": func(r *rig, s string) { r.typeChars(s) },
	} {
		t.Run(name, func(t *testing.T) {
			r := start(t, true, false)
			r.press("enter", "down", "enter", "enter")
			r.wait("Admin password")
			typeIt(r, "Pa55")
			r.wait(bullets(4))
			// "?" is text while a password is typed, not the help key.
			r.press("?")
			r.wait(bullets(5))
			r.backspace(1)
			typeIt(r, "-w0rd!zq")
			r.wait(bullets(12))
			r.press("enter")
			r.wait("Claude Code launches.")
			r.press("enter")
			m, after := r.finish()
			if m.ExitCode() != 0 || !strings.HasSuffix(after, "Done.\n") {
				t.Errorf("exit %d, after quit %q", m.ExitCode(), after)
			}
			r.wantSudoInput()
			r.noLeak(m, after)
			if strings.Contains(r.raw.String(), helpMarker) {
				t.Error("\"?\" opened the help")
			}
		})
	}
}

func TestPasswordMultibyteBackspace(t *testing.T) {
	r := start(t, true, false)
	r.press("enter", "down", "enter", "enter")
	r.wait("Admin password")
	r.press("é€x")
	r.wait(bullets(3))
	r.backspace(3)
	r.press(password)
	r.wait(bullets(12))
	r.press("enter")
	r.wait("Claude Code launches.")
	r.press("enter")
	m, after := r.finish()
	r.wantSudoInput()
	r.noLeak(m, after)
}

func TestEmptyPasswordRunsNothing(t *testing.T) {
	r := start(t, true, false)
	r.press("enter", "down", "enter", "enter")
	r.wait("Admin password")
	r.press("enter")
	r.wait("The password is empty")
	r.press("ctrl+c")
	m, after := r.finish()
	if m.ExitCode() != 130 || !strings.HasSuffix(after, "Cancelled.\n") {
		t.Errorf("exit %d, after quit %q", m.ExitCode(), after)
	}
	r.noCalls()
}

func TestEscAtFirstQuestionCancels(t *testing.T) {
	r := start(t, true, false)
	r.press("esc")
	m, after := r.finish()
	if m.ExitCode() != 130 || !strings.HasSuffix(after, "Cancelled.\n") {
		t.Errorf("exit %d, after quit %q", m.ExitCode(), after)
	}
	r.noCalls()
}

func TestEscAtPasswordGoesBack(t *testing.T) {
	r := start(t, true, false)
	r.press("enter", "down", "enter", "enter")
	r.wait("Admin password")
	r.press(password)
	r.wait(bullets(12))
	r.press("esc")
	r.wait("Admin password for sudo", "Type it now")
	r.press("esc", "esc", "esc")
	m, after := r.finish()
	if m.ExitCode() != 130 || !strings.HasSuffix(after, "Cancelled.\n") {
		t.Errorf("exit %d, after quit %q", m.ExitCode(), after)
	}
	r.noCalls()
	r.noLeak(m, after)
}

func TestRemoteFixListedHostTypedPassword(t *testing.T) {
	r := start(t, true, false)
	r.press("down", "enter", "down", "enter", "enter")
	r.wait("Admin password")
	r.press(password)
	r.wait(bullets(12))
	r.press("enter")
	r.wait("remote ok")
	r.press("enter")
	m, after := r.finish()
	probes, execs := r.ssh.snapshot()
	if len(probes) != 1 || !contains(probes[0].args, "mini") {
		t.Errorf("probes = %+v", probes)
	}
	if len(execs) != 1 || execs[0].input == nil || *execs[0].input != password+"\n" || !contains(execs[0].args, "mini") {
		t.Errorf("execs = %+v", execs)
	}
	if !strings.Contains(after, "remote ok\n") || strings.Contains(after, "\x1b[31m") || strings.Contains(after, "\r") {
		t.Errorf("after quit = %q", after)
	}
	if len(r.mac.all()) != 0 {
		t.Errorf("This Mac ran %v", r.mac.all())
	}
	r.noLeak(m, after)
}

func TestAnotherMacRejectsInvalidHost(t *testing.T) {
	r := start(t, true, false)
	r.press("end", "enter")
	r.wait("ssh host")
	r.press("bad host;rm", "enter")
	r.wait("Not a valid ssh host")
	r.backspace(len("bad host;rm"))
	r.press("user@box", "enter")
	r.wait("What to run")
	r.press("enter")
	r.wait("remote ok")
	r.press("enter")
	_, after := r.finish()
	probes, execs := r.ssh.snapshot()
	if len(probes) != 1 || !contains(probes[0].args, "user@box") || contains(probes[0].args, "bad host;rm") {
		t.Errorf("probes = %+v", probes)
	}
	if len(execs) != 1 || execs[0].input != nil || !contains(execs[0].args, "user@box") {
		t.Errorf("execs = %+v", execs)
	}
	if !strings.HasSuffix(after, "Done.\n") {
		t.Errorf("after quit = %q", after)
	}
}

func TestFixPasswordFromFile(t *testing.T) {
	r := start(t, true, false)
	r.press("enter", "down", "enter", "down", "enter")
	r.wait("Password file")
	r.press("enter")
	r.wait("Enter a path")
	r.press("pw.txt", "enter")
	r.wait("Claude Code launches.")
	r.press("enter")
	m, after := r.finish()
	want := filepath.Join(r.h.App.Cwd, "pw.txt")
	if len(r.files) != 1 || r.files[0] != want || !filepath.IsAbs(r.files[0]) {
		t.Errorf("password files = %v, want %s", r.files, want)
	}
	r.wantSudoInput()
	r.noLeak(m, after)
}

func TestUnsupportedSystemRefusesThisMac(t *testing.T) {
	r := start(t, false, false)
	r.press("enter", "enter")
	r.wait("Not fixed (exit 2).")
	r.press("enter")
	m, after := r.finish()
	if m.ExitCode() != 0 || !strings.Contains(after, macfix.UnsupportedMessage+"\n") || !strings.Contains(after, "Not fixed (exit 2).\n") {
		t.Errorf("exit %d, after quit %q", m.ExitCode(), after)
	}
	r.noCalls()
}

func TestMenuEntryOpensAndEscReturns(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	before := h.State()
	var raw bytes.Buffer
	wait := func(text string) {
		t.Helper()
		teatest.WaitFor(t, io.TeeReader(h.TM.Output(), &raw), func(b []byte) bool { return bytes.Contains(b, []byte(text)) },
			teatest.WithDuration(apptest.Timeout), teatest.WithCheckInterval(5*time.Millisecond))
	}
	wait(tuiapp.FixTitle)
	// Catalog, Status, Doctor, then the fix entry (Re-apply is hidden without a saved catalog).
	h.Press("down", "down", "down", "enter")
	wait("which Mac?")
	h.Press("esc")
	wait("What do you want to do?")
	h.Press("ctrl+c")
	m := h.Finish()
	h.AssertUnchanged(before)
	if m.ExitCode() != 130 {
		t.Errorf("exit = %d", m.ExitCode())
	}
}

func TestAccessiblePasswordMaskIsAsterisks(t *testing.T) {
	r := start(t, true, true)
	r.press("enter", "down", "enter", "enter")
	r.wait("Admin password")
	r.press("abcdef")
	r.wait(strings.Repeat("*", 6))
	r.press("ctrl+c")
	m, _ := r.finish()
	if strings.Contains(r.raw.String(), "•") || strings.Contains(r.raw.String(), "abcdef") {
		t.Errorf("accessible screen: %q", r.raw.String())
	}
	if m.ExitCode() != 130 {
		t.Errorf("exit = %d", m.ExitCode())
	}
}

func contains(args []string, want string) bool {
	for _, a := range args {
		if strings.Contains(a, want) {
			return true
		}
	}
	return false
}
