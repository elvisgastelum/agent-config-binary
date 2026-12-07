package admin

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

// armDelay is how long a destructive confirmation ignores keys after it appears, so keys typed
// ahead or pressed twice never answer a question the user has not seen. Tests may shorten it.
var armDelay = 250 * time.Millisecond

// armMsg re-arms the guard that sent it, unless a newer disarm has happened since.
type armMsg struct {
	g   *guard
	seq int
}

// guard is the per-flow arming state of a destructive confirmation.
type guard struct {
	seq      int
	disarmed atomic.Bool
}

// lastGuard is the guard disarmed most recently; tests poll it to know a confirmation is armed.
var lastGuard atomic.Pointer[guard]

// disarm starts ignoring keys and returns the command that re-arms the guard after armDelay.
func (g *guard) disarm() tea.Cmd {
	g.seq++
	g.disarmed.Store(true)
	lastGuard.Store(g)
	seq := g.seq
	return tea.Tick(armDelay, func(time.Time) tea.Msg { return armMsg{g: g, seq: seq} })
}

// handle consumes the armed message of this guard and reports whether msg was one.
func (g *guard) handle(msg tea.Msg) bool {
	m, ok := msg.(armMsg)
	if !ok || m.g != g {
		return false
	}
	if m.seq == g.seq {
		g.disarmed.Store(false)
	}
	return true
}

// ignores reports whether msg is a key that must not act while the guard is disarmed.
func (g *guard) ignores(msg tea.Msg) bool {
	_, key := msg.(tea.KeyMsg)
	return key && g.disarmed.Load()
}

// wrapTo word-wraps s to width columns, hard-wrapping long words such as paths; an unknown
// width (0) or accessible mode leaves s as it is.
func wrapTo(env *tuiapp.Env, width int, s string) string {
	if width <= 0 || env.Accessible {
		return s
	}
	return ansi.Wrap(s, width, "")
}

// questionView stacks the title, the result lines and a question. The shell keeps only the top
// rows of a tall body, so when the lines would push the question off screen the earliest lines
// are dropped, under a note, and the question stays whole. An unknown height (0) or accessible
// mode keeps every line.
func questionView(env *tuiapp.Env, width, height int, title string, lines []string, question string) string {
	head := strings.Split(wrapTo(env, width, title), "\n")
	ask := strings.Split(wrapTo(env, width, question), "\n")
	var body []string
	if len(lines) > 0 {
		body = strings.Split(wrapTo(env, width, strings.Join(lines, "\n")), "\n")
	}
	if height > 0 && !env.Accessible && len(body) > 0 {
		// title, blank, body, blank, question must fit the rows the shell gives a flow
		avail := height - 4 - len(head) - 1 - 1 - len(ask)
		if len(body) > avail {
			keep := max(avail-1, 1)
			note := fmt.Sprintf("… %d earlier line(s)", len(body)-keep)
			body = append([]string{note}, body[len(body)-keep:]...)
		}
	}
	out := append([]string(nil), head...)
	out = append(out, "")
	if len(body) > 0 {
		out = append(out, body...)
		out = append(out, "")
	}
	return strings.Join(append(out, ask...), "\n")
}

// look draws prompt pieces in the display mode of the app.
type look struct{ env *tuiapp.Env }

func (l look) sgr(code, s string) string {
	if !l.env.Color || l.env.Accessible || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// cursor is the marker of the current line; selection never relies on color alone.
func (l look) cursor() string {
	if l.env.Accessible {
		return ">"
	}
	return "›"
}

func (l look) box(on bool) string {
	switch {
	case l.env.Accessible && on:
		return "[x]"
	case l.env.Accessible:
		return "[ ]"
	case on:
		return "◼"
	}
	return "◻"
}

// choice is one option of a multiselect.
type choice struct{ value, label string }

// multiPrompt picks any number of choices; enter with none checked is refused.
type multiPrompt struct {
	look
	message string
	opts    []choice
	on      []bool
	cur     int
	err     string
}

func newMulti(l look, message string, opts []choice, checked bool) *multiPrompt {
	p := &multiPrompt{look: l, message: message, opts: opts, on: make([]bool, len(opts))}
	for i := range p.on {
		p.on[i] = checked
	}
	return p
}

// key handles a key and reports whether the answer was submitted.
func (p *multiPrompt) key(k tea.KeyMsg) bool {
	p.err = ""
	switch k.String() {
	case "enter":
		if len(p.values()) == 0 {
			p.err = "Select at least one."
			return false
		}
		return true
	case " ":
		if len(p.opts) > 0 {
			p.on[p.cur] = !p.on[p.cur]
		}
	case "a":
		all := true
		for _, v := range p.on {
			all = all && v
		}
		for i := range p.on {
			p.on[i] = !all
		}
	case "up", "k":
		p.cur = max(p.cur-1, 0)
	case "down", "j":
		p.cur = min(p.cur+1, len(p.opts)-1)
	}
	return false
}

// values are the checked values, in option order.
func (p *multiPrompt) values() []string {
	var out []string
	for i, o := range p.opts {
		if p.on[i] {
			out = append(out, o.value)
		}
	}
	return out
}

func (p *multiPrompt) view() string {
	lines := []string{p.message}
	for i, o := range p.opts {
		mark, text := "  ", p.box(p.on[i])+" "+o.label
		if i == p.cur {
			mark, text = p.cursor()+" ", p.sgr("1;36", text)
		}
		lines = append(lines, mark+text)
	}
	if p.err != "" {
		lines = append(lines, p.sgr("31", p.err))
	}
	return strings.Join(lines, "\n")
}

// confirmPrompt asks yes or no; the highlighted answer starts on Yes.
type confirmPrompt struct {
	look
	message string
	yes     bool
}

func newConfirm(l look, message string) *confirmPrompt {
	return &confirmPrompt{look: l, message: message, yes: true}
}

// key handles a key and reports whether the answer was submitted.
func (p *confirmPrompt) key(k tea.KeyMsg) bool {
	switch k.String() {
	case "left", "right", "h", "l", "tab":
		p.yes = !p.yes
	case "y", "Y":
		p.yes = true
		return true
	case "n", "N":
		p.yes = false
		return true
	case "enter":
		return true
	}
	return false
}

func (p *confirmPrompt) view() string {
	yes, no := "Yes", "No"
	if p.yes {
		yes = p.cursor() + " " + p.sgr("1;36", yes)
	} else {
		no = p.cursor() + " " + p.sgr("1;36", no)
	}
	return p.message + "\n" + yes + " / " + no
}
