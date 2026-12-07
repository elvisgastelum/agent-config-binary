package tuicatalog

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

// prompt is one step of a flow: it reads keys and draws itself.
type prompt interface {
	// key handles a key and reports whether the answer was submitted.
	key(k tea.KeyMsg) bool
	view() string
	// captures is true while the prompt reads text.
	captures() bool
}

// option is one choice of a select or multiselect.
type option struct{ value, label, hint string }

// look draws prompt pieces in the display mode of the app.
type look struct{ env *tuiapp.Env }

func (l look) sgr(code, s string) string {
	if !l.env.Color || l.env.Accessible || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (l look) dim(s string) string { return l.sgr("2", s) }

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

// line draws one option row.
func (l look) line(current bool, prefix string, o option) string {
	mark := "  "
	text := prefix + o.label
	if current {
		mark = l.cursor() + " "
		text = l.sgr("1;36", text)
	}
	if o.hint != "" {
		text += "  " + l.dim("("+o.hint+")")
	}
	return mark + text
}

// clamp keeps a cursor inside n options.
func clamp(i, n int) int { return max(0, min(i, n-1)) }

// move applies a cursor key to cur; ok is false for any other key.
func move(k tea.KeyMsg, cur, n int) (int, bool) {
	switch k.String() {
	case "up", "k":
		return clamp(cur-1, n), true
	case "down", "j":
		return clamp(cur+1, n), true
	case "home", "g":
		return 0, true
	case "end", "G":
		return n - 1, true
	}
	return cur, false
}

// selectPrompt picks one option.
type selectPrompt struct {
	look
	message string
	opts    []option
	cur     int
}

func newSelect(l look, message string, opts []option, initial string) *selectPrompt {
	p := &selectPrompt{look: l, message: message, opts: opts}
	for i, o := range opts {
		if o.value == initial {
			p.cur = i
		}
	}
	return p
}

func (p *selectPrompt) key(k tea.KeyMsg) bool {
	if k.Type == tea.KeyEnter {
		return len(p.opts) > 0
	}
	p.cur, _ = move(k, p.cur, len(p.opts))
	return false
}

func (p *selectPrompt) captures() bool { return false }

func (p *selectPrompt) value() string { return p.opts[p.cur].value }

func (p *selectPrompt) index() int { return p.cur }

func (p *selectPrompt) view() string {
	lines := []string{p.message}
	for i, o := range p.opts {
		lines = append(lines, p.line(i == p.cur, "", o))
	}
	return strings.Join(lines, "\n")
}

// multiPrompt picks any number of options.
type multiPrompt struct {
	look
	message  string
	opts     []option
	on       []bool
	cur      int
	required bool
	err      string
}

func newMulti(l look, message string, opts []option, initial []string, required bool) *multiPrompt {
	p := &multiPrompt{look: l, message: message, opts: opts, on: make([]bool, len(opts)), required: required}
	for i, o := range opts {
		for _, v := range initial {
			if v == o.value {
				p.on[i] = true
			}
		}
	}
	return p
}

func (p *multiPrompt) key(k tea.KeyMsg) bool {
	p.err = ""
	if k.Type == tea.KeyEnter {
		if p.required && len(p.values()) == 0 {
			p.err = "Please select at least one option."
			return false
		}
		return true
	}
	if k.String() == " " && len(p.opts) > 0 {
		p.on[p.cur] = !p.on[p.cur]
		return false
	}
	p.cur, _ = move(k, p.cur, len(p.opts))
	return false
}

func (p *multiPrompt) captures() bool { return false }

// values are the selected values, in option order.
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
		lines = append(lines, p.line(i == p.cur, p.box(p.on[i])+" ", o))
	}
	if p.err != "" {
		lines = append(lines, p.sgr("31", p.err))
	}
	return strings.Join(lines, "\n")
}

// textPrompt reads one line of text.
type textPrompt struct {
	look
	message     string
	placeholder string
	text        []rune
	validate    func(string) string
	err         string
}

func newText(l look, message, placeholder, initial string, validate func(string) string) *textPrompt {
	return &textPrompt{look: l, message: message, placeholder: placeholder, text: []rune(initial), validate: validate}
}

func (p *textPrompt) key(k tea.KeyMsg) bool {
	switch k.Type {
	case tea.KeyEnter:
		if p.validate != nil {
			if p.err = p.validate(string(p.text)); p.err != "" {
				return false
			}
		}
		return true
	case tea.KeyBackspace:
		p.err = ""
		if len(p.text) > 0 {
			p.text = p.text[:len(p.text)-1]
		}
	case tea.KeyCtrlU:
		p.err = ""
		p.text = nil
	case tea.KeySpace:
		p.err = ""
		p.text = append(p.text, ' ')
	case tea.KeyRunes:
		p.err = ""
		p.text = append(p.text, k.Runes...)
	}
	return false
}

func (p *textPrompt) captures() bool { return true }

func (p *textPrompt) value() string { return string(p.text) }

func (p *textPrompt) view() string {
	shown := string(p.text)
	if shown == "" {
		shown = p.dim(p.placeholder)
	}
	lines := []string{p.message, p.cursor() + " " + shown}
	if p.err != "" {
		lines = append(lines, p.sgr("31", p.err))
	}
	return strings.Join(lines, "\n")
}

// confirmPrompt asks yes or no, after an optional body.
type confirmPrompt struct {
	look
	// body is drawn above the question; room is the lines it may take, 0 for any.
	body    func(room int) []string
	room    func() int
	message string
	yes     bool
}

func newConfirm(l look, message string, body func(room int) []string, room func() int) *confirmPrompt {
	return &confirmPrompt{look: l, body: body, room: room, message: message, yes: true}
}

func (p *confirmPrompt) key(k tea.KeyMsg) bool {
	switch k.String() {
	case "left", "right", "h", "l", "tab":
		p.yes = !p.yes
	case "y":
		p.yes = true
		return true
	case "n":
		p.yes = false
		return true
	case "enter":
		return true
	}
	return false
}

func (p *confirmPrompt) captures() bool { return false }

func (p *confirmPrompt) view() string {
	var lines []string
	if p.body != nil {
		room := 0
		if p.room != nil {
			room = p.room() - 2 // the question and its answers
		}
		lines = p.body(room)
	}
	yes, no := "  Yes", "  No"
	if p.yes {
		yes = p.cursor() + " " + p.sgr("1;36", "Yes")
	} else {
		no = p.cursor() + " " + p.sgr("1;36", "No")
	}
	lines = append(lines, p.message, yes+"   "+no)
	return strings.Join(lines, "\n")
}
