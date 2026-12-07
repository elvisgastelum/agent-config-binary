// Package tuimacfix is the Fix Claude Code flow of the full-screen app, like fixFlow in TS
// src/tui.ts: which Mac, diagnose or fix, and for fix where the admin password comes from.
// The password is typed into a dedicated masked reader (secret), never a string field of the
// model; it is handed to the fixer once, which sends it to sudo or ssh on stdin only.
package tuimacfix

import (
	"bytes"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/elvisgastelum/agent-config/internal/macfix"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

// EntryID is the main menu entry the flow opens from (TS "fix-claude").
const EntryID = "fix-claude"

func init() {
	tuiapp.RegisterFlow(EntryID, func(env *tuiapp.Env) tuiapp.Flow { return New(env, RealDeps(env), false) })
}

// Deps are the fixer's side effects; tests replace them so nothing runs sudo or ssh for real.
type Deps struct {
	// System is the Mac "This Mac" runs on.
	System func() macfix.System
	// Supported is false off macOS: "This Mac" then refuses like the CLI.
	Supported bool
	// SSH runs ssh for a remote Mac, writing its output to w.
	SSH func(stdout, stderr io.Writer) macfix.SSH
	// Hosts lists the hosts of ~/.ssh/config.
	Hosts func() []string
	// PasswordFile reads the first line of a password file.
	PasswordFile func(path string) (string, error)
}

// RealDeps runs the real fixer over env's paths.
func RealDeps(env *tuiapp.Env) Deps {
	p := env.App.Paths()
	return Deps{
		System:       func() macfix.System { return macfix.RealSystem{Paths: p} },
		Supported:    macfix.Supported,
		SSH:          func(o, e io.Writer) macfix.SSH { return macfix.RealSSH{Stdout: o, Stderr: e} },
		Hosts:        func() []string { return macfix.SSHHosts(p.Home()) },
		PasswordFile: macfix.PasswordFromFile,
	}
}

type step int

const (
	stepMachine step = iota
	stepHost
	stepMode
	stepSource
	stepPassword
	stepFile
	stepRunning
	stepResult
)

// otherHost is the "Another Mac over ssh" value; it can never be a host name.
const otherHost = "\x00other"

type option struct{ value, label, hint string }

// choice is a select prompt.
type choice struct {
	title   string
	options []option
	cursor  int
}

func (c *choice) value() string { return c.options[c.cursor].value }

// doneMsg ends a run with the lines to show: never the password.
type doneMsg struct{ lines []string }

// flow is the fix flow. It has no string field for the password: only pw, a secret.
type flow struct {
	env        *tuiapp.Env
	deps       Deps
	standalone bool

	step    step
	history []step

	machine, mode, source choice
	host, file            []rune
	pw                    *secret
	invalid               string
	lines                 []string
	height                int
}

// New opens the fix flow. A standalone flow (agi fix-claude-code in a terminal) quits the app
// when it ends and cancels with 130 on Esc at its first question; otherwise it returns to the
// menu.
func New(env *tuiapp.Env, deps Deps, standalone bool) tuiapp.Flow {
	machines := []option{{value: "", label: "This Mac"}}
	if deps.Hosts != nil {
		for _, h := range deps.Hosts() {
			machines = append(machines, option{value: h, label: h, hint: "ssh host"})
		}
	}
	machines = append(machines, option{value: otherHost, label: "Another Mac over ssh",
		hint: "type an alias or user@host; agent-config must be installed there"})
	return &flow{
		env: env, deps: deps, standalone: standalone,
		machine: choice{title: tuiapp.FixTitle + ": which Mac?", options: machines},
		mode: choice{title: "What to run", options: []option{
			{value: string(macfix.ModeDiagnose), label: "Diagnose", hint: "read-only report"},
			{value: string(macfix.ModeFix), label: "Fix", hint: "remove the quarantine flag, restart syspolicyd if needed"},
		}},
		source: choice{title: "Admin password for sudo", options: []option{
			{value: "type", label: "Type it now", hint: "hidden; not saved, not shown, not an argument"},
			{value: "file", label: "Read it from a file", hint: "the first line of a file you name"},
			{value: "none", label: "No password", hint: "only works when sudo is passwordless"},
		}},
	}
}

// Init implements tuiapp.Flow: the result view fits the log to the height.
func (f *flow) Init() tea.Cmd { return tea.WindowSize() }

// CapturesInput implements tuiapp.InputCapturer: "?" is typed while a text prompt is open.
func (f *flow) CapturesInput() bool {
	return f.step == stepHost || f.step == stepPassword || f.step == stepFile
}

// Update implements tuiapp.Flow.
func (f *flow) Update(msg tea.Msg) (tuiapp.Flow, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		f.height = m.Height
	case doneMsg:
		f.lines, f.step = m.lines, stepResult
		f.env.Report(m.lines...)
	case tea.KeyMsg:
		return f.key(m)
	}
	return f, nil
}

func (f *flow) key(k tea.KeyMsg) (tuiapp.Flow, tea.Cmd) {
	switch f.step {
	case stepRunning:
		return f, nil
	case stepResult:
		switch k.String() {
		case "enter", "esc", "q":
			return f.end(tuiapp.ExitOK)
		}
		return f, nil
	}
	if k.Type == tea.KeyEsc {
		return f.back()
	}
	f.invalid = ""
	switch f.step {
	case stepMachine, stepMode, stepSource:
		c := f.current()
		if k.Type != tea.KeyEnter {
			c.cursor = moveCursor(k, c.cursor, len(c.options))
			return f, nil
		}
		return f.chose()
	case stepPassword:
		switch k.Type {
		case tea.KeyEnter:
			if f.pw.empty() {
				f.invalid = "The password is empty"
				return f, nil
			}
			return f.run()
		case tea.KeyBackspace:
			f.pw.backspace()
		case tea.KeyRunes, tea.KeySpace:
			f.pw.add(k.Runes)
		}
		return f, nil
	case stepHost, stepFile:
		in := &f.host
		if f.step == stepFile {
			in = &f.file
		}
		switch k.Type {
		case tea.KeyEnter:
			return f.submitText(strings.TrimSpace(string(*in)))
		case tea.KeyBackspace:
			if len(*in) > 0 {
				*in = (*in)[:len(*in)-1]
			}
		case tea.KeyRunes, tea.KeySpace:
			*in = append(*in, k.Runes...)
		}
	}
	return f, nil
}

// end closes the flow: back to the menu, or quit the standalone app with code.
func (f *flow) end(code int) (tuiapp.Flow, tea.Cmd) {
	f.dropPassword()
	if f.standalone {
		return f, tuiapp.Quit(code)
	}
	return nil, nil
}

// back goes one question back; at the first one it leaves the flow (a cancel when standalone).
func (f *flow) back() (tuiapp.Flow, tea.Cmd) {
	f.invalid = ""
	if f.step == stepPassword {
		f.dropPassword()
	}
	if len(f.history) == 0 {
		return f.end(tuiapp.ExitCancelled)
	}
	f.step = f.history[len(f.history)-1]
	f.history = f.history[:len(f.history)-1]
	return f, nil
}

func (f *flow) next(s step) {
	f.history = append(f.history, f.step)
	f.step = s
}

func (f *flow) current() *choice {
	switch f.step {
	case stepMode:
		return &f.mode
	case stepSource:
		return &f.source
	}
	return &f.machine
}

func (f *flow) chose() (tuiapp.Flow, tea.Cmd) {
	switch f.step {
	case stepMachine:
		if f.machine.value() == otherHost {
			f.next(stepHost)
		} else {
			f.next(stepMode)
		}
	case stepMode:
		if f.mode.value() != string(macfix.ModeFix) {
			return f.run()
		}
		f.next(stepSource)
	case stepSource:
		switch f.source.value() {
		case "type":
			f.dropPassword()
			f.pw = newSecret()
			f.next(stepPassword)
		case "file":
			f.next(stepFile)
		default:
			return f.run()
		}
	}
	return f, nil
}

func (f *flow) submitText(v string) (tuiapp.Flow, tea.Cmd) {
	if f.step == stepHost {
		if !macfix.IsSafeHost(v) {
			f.invalid = "Not a valid ssh host"
			return f, nil
		}
		f.next(stepMode)
		return f, nil
	}
	if v == "" {
		f.invalid = "Enter a path"
		return f, nil
	}
	return f.run()
}

// Close implements tuiapp.Closer: Ctrl+C mid-entry wipes the typed password too.
func (f *flow) Close() { f.dropPassword() }

func (f *flow) dropPassword() {
	if f.pw != nil {
		f.pw.wipe()
		f.pw = nil
	}
}

// target is the remote host, or "" for this Mac.
func (f *flow) target() string {
	if v := f.machine.value(); v != otherHost {
		return v
	}
	return strings.TrimSpace(string(f.host))
}

// run starts the fixer off the bubbletea goroutine. The typed password moves out of the model
// into the command, which takes it (wiping the buffer) only when it runs.
func (f *flow) run() (tuiapp.Flow, tea.Cmd) {
	r := runner{deps: f.deps, host: f.target(), mode: macfix.Mode(f.mode.value())}
	if r.mode == macfix.ModeFix {
		switch f.source.value() {
		case "type":
			r.typed, f.pw = f.pw, nil
		case "file":
			r.file = strings.TrimSpace(string(f.file))
			if !filepath.IsAbs(r.file) {
				r.file = filepath.Join(f.cwd(), r.file)
			}
		}
	}
	f.next(stepRunning)
	f.history = nil
	return f, r.cmd
}

func (f *flow) cwd() string {
	if f.env.App != nil && f.env.App.Cwd != "" {
		return f.env.App.Cwd
	}
	abs, _ := filepath.Abs(".")
	return abs
}

// runner is one run of the fixer; it holds the typed password only until cmd takes it.
type runner struct {
	deps  Deps
	host  string
	mode  macfix.Mode
	typed *secret
	file  string
}

// cmd runs the fixer and reports its lines, like fixFlow's log lines in TS.
func (r runner) cmd() tea.Msg {
	var pw *string
	switch {
	case r.typed != nil:
		p := r.typed.take()
		pw = &p
	case r.file != "":
		p, err := r.deps.PasswordFile(r.file)
		if err != nil {
			return doneMsg{lines: []string{"error: " + err.Error()}}
		}
		pw = &p
	}
	lines, code, err := r.fix(pw)
	switch {
	case err != nil:
		lines = append(lines, "error: "+err.Error())
	case code == 0:
		lines = append(lines, "Claude Code launches.")
	default:
		lines = append(lines, fmt.Sprintf("Not fixed (exit %d).", code))
	}
	return doneMsg{lines: lines}
}

func (r runner) fix(pw *string) ([]string, int, error) {
	if r.host == "" {
		var say reporter
		if !r.deps.Supported {
			say.Fail(macfix.UnsupportedMessage)
			return say.lines, macfix.ExitRefused, nil
		}
		code, err := macfix.RunFix(r.deps.System(), macfix.Options{Mode: r.mode, Password: pw}, &say)
		return say.lines, code, err
	}
	// ssh's output goes to a log shown in the result view, never onto the screen: ssh runs
	// with BatchMode=yes, so it never prompts on the terminal either.
	var out lockedBuffer
	code, err := macfix.RunRemote(r.deps.SSH(&out, &out), macfix.RemoteOptions{Host: r.host, Mode: r.mode, Password: pw})
	return logLines(out.String()), code, err
}

// reporter keeps the fixer's progress as lines, in the CLI's plain format.
type reporter struct{ lines []string }

func (r *reporter) Section(t string) { r.lines = append(r.lines, t) }
func (r *reporter) OK(t string)      { r.lines = append(r.lines, "  ok   "+t) }
func (r *reporter) Fail(t string)    { r.lines = append(r.lines, "  FAIL "+t) }
func (r *reporter) Info(t string)    { r.lines = append(r.lines, "  ..   "+t) }

// lockedBuffer is ssh's stdout and stderr together.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// logLines splits remote output into plain lines: escape sequences and carriage returns that
// would move the cursor are dropped, so the screen is never corrupted.
func logLines(s string) []string {
	s = strings.TrimRight(ansi.Strip(s), "\r\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if j := strings.LastIndex(strings.TrimRight(l, "\r"), "\r"); j >= 0 {
			l = l[j+1:]
		}
		lines[i] = strings.Map(func(r rune) rune {
			if (r < 0x20 && r != '\t') || r == 0x7f {
				return -1
			}
			return r
		}, l)
	}
	return lines
}

func moveCursor(k tea.KeyMsg, cur, n int) int {
	switch k.String() {
	case "up", "k":
		cur--
	case "down", "j":
		cur++
	case "home", "g":
		cur = 0
	case "end", "G":
		cur = n - 1
	}
	return max(0, min(cur, n-1))
}

// View implements tuiapp.Flow. The password view shows one mask symbol per typed character
// and never the characters.
func (f *flow) View() string {
	switch f.step {
	case stepHost:
		return f.textView("ssh host (an alias or user@host)", string(f.host))
	case stepFile:
		return f.textView("Password file", string(f.file))
	case stepPassword:
		mask := "•"
		if f.env.Accessible {
			mask = "*"
		}
		return f.textView("Admin password", strings.Repeat(mask, f.pw.count()))
	case stepRunning:
		where := "this Mac"
		if h := f.target(); h != "" {
			where = h
		}
		return fmt.Sprintf("Running %s on %s…", f.mode.value(), where)
	case stepResult:
		return f.resultView()
	}
	return f.choiceView(f.current())
}

func (f *flow) choiceView(c *choice) string {
	var b strings.Builder
	b.WriteString(c.title + "\n")
	for i, o := range c.options {
		mark, text := "  ", o.label
		if i == c.cursor {
			mark = f.cursor() + " "
			text = f.sgr("1;36", text)
		}
		if o.hint != "" && i == c.cursor {
			text += "  " + f.sgr("2", "("+o.hint+")")
		}
		b.WriteString(mark + text + "\n")
	}
	return b.String()
}

func (f *flow) textView(title, value string) string {
	s := title + "\n" + f.cursor() + " " + value + "\n"
	if f.invalid != "" {
		s += f.sgr("33", f.invalid) + "\n"
	}
	return s
}

func (f *flow) resultView() string {
	lines := f.lines
	if room := f.height - 8; f.height > 0 && len(lines) > room && room > 0 {
		lines = append([]string{fmt.Sprintf("… %d earlier line(s), printed after quit", len(lines)-room+1)},
			lines[len(lines)-room+1:]...)
	}
	return tuiapp.FixTitle + "\n\n" + strings.Join(lines, "\n") + "\n\n" + f.sgr("2", "enter: done")
}

func (f *flow) cursor() string {
	if f.env.Accessible {
		return ">"
	}
	return "›"
}

func (f *flow) sgr(code, s string) string {
	if !f.env.Color || f.env.Accessible {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
