// Package tuiapp is the full-screen agi app: the 0.26 main menu, the key map, accessible mode
// and the results printed after quit. Menu entries open flows; each flow drives internal/app
// only. Later tickets plug their flows in through Entry.Open.
package tuiapp

import (
	"fmt"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Exit codes the shell ends with.
const (
	// ExitOK is a normal exit through the Exit entry.
	ExitOK = 0
	// ExitCancelled is Ctrl+C anywhere, or Esc at the main menu (a clack cancel in 0.26).
	ExitCancelled = 130
)

// MinWidth and MinHeight are the smallest terminal the full-screen layout fits.
const (
	MinWidth  = 80
	MinHeight = 24
)

// Flow is the view a menu entry opens. It runs until its Update returns a nil Flow or the Back
// command (both return to the menu), or Quit.
// The shell handles Ctrl+C and "?" before a flow sees them; Esc reaches the flow, which goes
// back one of its own views or returns Back from its first one.
type Flow interface {
	Init() tea.Cmd
	Update(msg tea.Msg) (Flow, tea.Cmd)
	// View is the flow's body; the shell adds the header and the key line and clips it to fit.
	View() string
}

// InputCapturer is implemented by a flow that is reading text, so "?" reaches it as a key.
type InputCapturer interface {
	CapturesInput() bool
}

// Pager is implemented by a read-only flow whose text can be longer or wider than the screen,
// such as Status and Doctor. In full-screen mode the shell pins its title, wraps every line to
// the width without dropping a character and scrolls the lines with ↑/↓ (k/j), PgUp/PgDn,
// Home/End (g/G); every other key still reaches the flow. Accessible mode prints View whole.
type Pager interface {
	Flow
	Page() (title string, lines []string)
}

// Closer is implemented by a flow that holds something to drop when the app quits under it,
// such as a typed password on Ctrl+C.
type Closer interface {
	Close()
}

// Env is what flows share: the app, the display mode and the after-quit results.
type Env struct {
	// App is the only way flows change or read state.
	App *app.App
	// Accessible renders plain lines with ASCII symbols and no color.
	Accessible bool
	// Color allows ANSI styling; it is off in accessible mode and under NO_COLOR.
	Color bool

	results []string
}

// Report adds lines printed to stdout after the app quits, such as apply results, kept-file
// notices and re-apply warnings.
func (e *Env) Report(lines ...string) { e.results = append(e.results, lines...) }

// Results is every reported line, in order.
func (e *Env) Results() []string { return append([]string(nil), e.results...) }

// Entry is one main menu line.
type Entry struct {
	// ID is the TS menu value, such as "status".
	ID string
	// Label is the menu text.
	Label string
	// Hint explains the entry; nil means none.
	Hint func(env *Env) string
	// Show hides the entry when it returns false; nil means always shown.
	Show func(env *Env) bool
	// Open builds the entry's flow. nil means the flow is not built yet: a "not available yet"
	// view opens instead. The "exit" entry needs none.
	Open func(env *Env) Flow
}

type backMsg struct{}

type quitMsg struct{ code int }

// Back closes the current flow and returns to the main menu.
func Back() tea.Msg { return backMsg{} }

// Quit ends the app with code, after the flow is done (self-update quits after it updates).
func Quit(code int) tea.Cmd { return func() tea.Msg { return quitMsg{code: code} } }

// ChildDone reports that a child process started with RunChild ended.
type ChildDone struct {
	// Tag is the tag passed to RunChild.
	Tag string
	// Err is the process error, nil on exit status 0.
	Err error
}

// RunChild runs c with the terminal handed over to it (tea.ExecProcess) and then delivers a
// ChildDone to the flow. Flows run every child process through it or through a log view.
func RunChild(tag string, c *exec.Cmd) tea.Cmd {
	return tea.ExecProcess(c, func(err error) tea.Msg { return ChildDone{Tag: tag, Err: err} })
}

// Model is the app shell: the menu, the open flow, the help view and the size gate.
type Model struct {
	env     *Env
	entries []Entry
	visible []Entry
	cursor  int
	flow    Flow
	help    bool
	width   int
	height  int
	code    int
	done    bool
	// offset is the first wrapped line a Pager flow shows.
	offset int
	// standalone is an app opened straight on one flow: closing the flow quits the app.
	standalone bool
}

// New builds the shell over env with entries (DefaultEntries when nil). A registered start
// flow with something to show (RegisterStartFlow) opens before the menu.
func New(env *Env, entries []Entry) *Model {
	m := newModel(env, entries)
	m.flow = startFlow(env)
	return m
}

func newModel(env *Env, entries []Entry) *Model {
	if entries == nil {
		entries = DefaultEntries()
	}
	m := &Model{env: env, entries: entries}
	m.refresh()
	return m
}

// NewStandalone builds the shell opened straight on the flow open returns, without the main
// menu, like TS runFixTui: when the flow closes (Back or a nil Flow) the app quits with ExitOK,
// and a flow that cancels returns Quit(ExitCancelled) itself.
func NewStandalone(env *Env, open func(env *Env) Flow) *Model {
	m := newModel(env, nil)
	m.flow, m.standalone = open(env), true
	return m
}

// ExitCode is the code the app ended with.
func (m *Model) ExitCode() int { return m.code }

// Env is the shared flow environment, holding the results to print after quit.
func (m *Model) Env() *Env { return m.env }

func (m *Model) refresh() {
	m.visible = m.visible[:0]
	for _, e := range m.entries {
		if e.Show == nil || e.Show(m.env) {
			m.visible = append(m.visible, e)
		}
	}
	m.cursor = min(m.cursor, max(len(m.visible)-1, 0))
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	if m.flow != nil {
		return m.flow.Init()
	}
	return nil
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case quitMsg:
		return m.quit(msg.code)
	case backMsg:
		if m.standalone {
			return m.quit(ExitOK)
		}
		m.flow, m.offset = nil, 0
		m.refresh()
		return m, nil
	case tea.KeyMsg:
		if msg.Type == tea.KeyCtrlC {
			return m.quit(ExitCancelled)
		}
		// The too-small notice hides the screen: no key may act on what the user cannot see.
		if m.tooSmall() {
			return m, nil
		}
		// Keys typed faster than a read arrive as one message, such as "jj": take them one
		// by one unless a flow is reading text.
		if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste && !m.capturing() {
			var cmds []tea.Cmd
			for _, r := range msg.Runes {
				_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: msg.Alt})
				cmds = append(cmds, cmd)
				if m.done {
					break
				}
			}
			return m, tea.Sequence(cmds...)
		}
		if m.help {
			if s := msg.String(); s == "?" || s == "esc" || s == "q" || s == "enter" {
				m.help = false
			}
			return m, nil
		}
		if msg.String() == "?" && !m.capturing() {
			m.help = true
			return m, nil
		}
		if m.flow == nil {
			return m.menuKey(msg)
		}
		if p, ok := m.flow.(Pager); ok && m.pageKey(p, msg) {
			return m, nil
		}
	}
	if m.flow != nil {
		var cmd tea.Cmd
		if m.flow, cmd = m.flow.Update(msg); m.flow == nil {
			if m.standalone {
				return m.quit(ExitOK)
			}
			m.offset = 0
			m.refresh()
		}
		return m, cmd
	}
	return m, nil
}

// tooSmall reports a known full-screen size below MinWidth x MinHeight.
func (m *Model) tooSmall() bool {
	return !m.env.Accessible && m.width > 0 && (m.width < MinWidth || m.height < MinHeight)
}

func (m *Model) capturing() bool {
	c, ok := m.flow.(InputCapturer)
	return ok && c.CapturesInput()
}

func (m *Model) quit(code int) (tea.Model, tea.Cmd) {
	if c, ok := m.flow.(Closer); ok {
		c.Close()
	}
	m.code, m.done = code, true
	return m, tea.Quit
}

func (m *Model) menuKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "k":
		m.cursor = max(m.cursor-1, 0)
	case "down", "j":
		m.cursor = min(m.cursor+1, len(m.visible)-1)
	case "home", "g":
		m.cursor = 0
	case "end", "G":
		m.cursor = len(m.visible) - 1
	case "esc":
		// Esc at the main menu cancels the prompt, as clack's select does in 0.26.
		return m.quit(ExitCancelled)
	case "enter":
		e := m.visible[m.cursor]
		if e.ID == "exit" {
			return m.quit(ExitOK)
		}
		m.offset = 0
		if open := opener(e); open == nil {
			m.flow = NotAvailable(e.Label)
		} else {
			m.flow = open(m.env)
		}
		if m.flow == nil {
			m.refresh()
			return m, nil
		}
		return m, m.flow.Init()
	}
	return m, nil
}

// View implements tea.Model.
func (m *Model) View() string {
	if m.done {
		return ""
	}
	if m.tooSmall() {
		return fmt.Sprintf("Terminal too small: %dx%d.\nagent-config needs at least %dx%d.\nEnlarge the window, or press Ctrl+C to quit.",
			m.width, m.height, MinWidth, MinHeight)
	}
	header := m.style("1", "agent-config") + " v" + version.Version
	var body, keys string
	switch {
	case m.help:
		body, keys = helpText(m.env.Accessible), "esc/?: close help"
	case m.flow != nil:
		body, keys = m.flow.View(), "esc: back · ?: help · ctrl+c: quit"
		if p, ok := m.flow.(Pager); ok && m.paging() {
			var scrolls bool
			if body, scrolls = m.pageView(p); scrolls {
				keys = "↑/↓ pgup/pgdn: scroll · esc: back · ?: help · ctrl+c: quit"
			}
		}
	default:
		body, keys = m.menuView(), "↑/↓: move · enter: select · ?: help · ctrl+c: quit"
	}
	if m.env.Accessible {
		keys = strings.NewReplacer("↑/↓", "up/down", "·", "|").Replace(keys)
	}
	return m.layout(header, body, keys)
}

// layout stacks header, body and key line; in full-screen mode it clips each line to the
// width and the body to the height, so the screen never scrolls.
func (m *Model) layout(header, body, keys string) string {
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	if !m.env.Accessible && m.height > 0 {
		room := m.height - 4 // header, blank, blank, key line
		if len(lines) > room {
			hidden := len(lines) - room + 1
			lines = append(lines[:room-1], fmt.Sprintf("… %d more line(s)", hidden))
		}
	}
	all := append([]string{header, ""}, lines...)
	all = append(all, "", m.style("2", keys))
	if !m.env.Accessible && m.width > 0 {
		for i, l := range all {
			all[i] = clip(l, m.width)
		}
	}
	return strings.Join(all, "\n")
}

// paging reports a known full-screen size, where a Pager flow is wrapped and scrolled.
func (m *Model) paging() bool { return !m.env.Accessible && m.width > 0 && m.height > 0 }

// pageLines is a Pager's title and its lines hard-wrapped to the width, keeping every
// character (spaces too), and how many wrapped lines fit under the title: all of them, or the
// room left by the "lines a-b of n" position line.
func (m *Model) pageLines(p Pager) (title string, lines []string, window int) {
	title, raw := p.Page()
	for _, l := range raw {
		lines = append(lines, strings.Split(ansi.Hardwrap(l, m.width, true), "\n")...)
	}
	room := m.height - 4 - 2 // header, blanks and key line; title and blank
	if len(lines) <= room {
		return title, lines, len(lines)
	}
	return title, lines, max(room-1, 1)
}

// pageView is a Pager's visible page and whether it scrolls. It reads offset clamped to the
// text (a resize can leave it past the end) and never writes the model.
func (m *Model) pageView(p Pager) (string, bool) {
	title, lines, window := m.pageLines(p)
	off := min(max(m.offset, 0), len(lines)-window)
	page := append([]string{title, ""}, lines[off:off+window]...)
	scrolls := window < len(lines)
	if scrolls {
		page = append(page, m.style("2", fmt.Sprintf("lines %d-%d of %d", off+1, off+window, len(lines))))
	}
	return strings.Join(page, "\n"), scrolls
}

// pageKey scrolls a Pager flow and reports whether msg was a scroll key.
func (m *Model) pageKey(p Pager, msg tea.KeyMsg) bool {
	if !m.paging() {
		return false
	}
	_, lines, window := m.pageLines(p)
	last := len(lines) - window
	m.offset = min(max(m.offset, 0), last)
	switch msg.String() {
	case "up", "k":
		m.offset--
	case "down", "j":
		m.offset++
	case "pgup":
		m.offset -= window
	case "pgdown":
		m.offset += window
	case "home", "g":
		m.offset = 0
	case "end", "G":
		m.offset = last
	default:
		return false
	}
	m.offset = min(max(m.offset, 0), last)
	return true
}

func (m *Model) menuView() string {
	var b strings.Builder
	b.WriteString(Tagline + "\n\n")
	b.WriteString("What do you want to do?\n")
	for i, e := range m.visible {
		if i != m.cursor {
			b.WriteString("  " + e.Label + "\n")
			continue
		}
		line := e.Label
		if e.Hint != nil {
			if h := e.Hint(m.env); h != "" {
				line += " (" + h + ")"
			}
		}
		if m.width > 2 && !m.env.Accessible {
			line = clip(line, m.width-2)
		}
		b.WriteString(m.marker() + " " + m.style("1;36", line) + "\n")
	}
	return b.String()
}

// marker is the cursor symbol: selection never relies on color alone.
func (m *Model) marker() string {
	if m.env.Accessible {
		return ">"
	}
	return "›"
}

// style wraps s in an SGR sequence when color is allowed.
func (m *Model) style(sgr, s string) string {
	if !m.env.Color {
		return s
	}
	return "\x1b[" + sgr + "m" + s + "\x1b[0m"
}

// clip cuts a styled line to width terminal cells, ending it with "…".
func clip(s string, width int) string {
	if ansi.StringWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// helpText is the key help.
func helpText(accessible bool) string {
	up, down := "↑ / k", "↓ / j"
	if accessible {
		up, down = "up / k", "down / j"
	}
	return strings.Join([]string{
		"Keys",
		"",
		fmt.Sprintf("  %-10s move up", up),
		fmt.Sprintf("  %-10s move down", down),
		fmt.Sprintf("  %-10s open the selected entry", "enter"),
		fmt.Sprintf("  %-10s scroll a long view by a page (g / G: top / bottom)", "pgup/pgdn"),
		fmt.Sprintf("  %-10s go back one view (cancels at the main menu)", "esc"),
		fmt.Sprintf("  %-10s show or hide this help", "?"),
		fmt.Sprintf("  %-10s quit (exit code 130)", "ctrl+c"),
	}, "\n")
}
