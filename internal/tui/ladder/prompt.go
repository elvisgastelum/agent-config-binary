package ladder

import (
	"slices"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// kind is the shape of a prompt, after the clack prompts TS src/tui.ts uses.
type kind int

const (
	selectKind kind = iota
	multiKind
	textKind
)

type option struct {
	value, label, hint string
}

// prompt is one question of the flow: a select, a multiselect or a text input.
type prompt struct {
	kind    kind
	message string
	// header is a line shown above the message, such as the runtime being customized.
	header string
	// detail is long text that goes with the question, such as the plan. Full screen shows it
	// below the keys, where the clipped body loses it first; accessible mode prints lines and
	// the terminal keeps the last ones, so it comes before the question there.
	detail  string
	options []option
	cursor  int
	// picked is a multiselect's answer in clack's order: the initial values as given, then
	// each newly checked value appended; "a" and "i" set it in option order.
	picked []string
	// text and placeholder are for a text prompt; validate refuses a value with a message.
	text        string
	placeholder string
	validate    func(string) string
	// err is the last refusal, shown until the next key.
	err string
}

func newSelect(message string, opts []option, initial string) *prompt {
	p := &prompt{kind: selectKind, message: message, options: opts}
	for i, o := range opts {
		if o.value == initial {
			p.cursor = i
		}
	}
	return p
}

func newMulti(message string, opts []option, initial []string) *prompt {
	return &prompt{kind: multiKind, message: message, options: opts, picked: slices.Clone(initial)}
}

func newText(message, placeholder, initial string, validate func(string) string) *prompt {
	return &prompt{kind: textKind, message: message, placeholder: placeholder, text: initial, validate: validate}
}

// selected is the chosen values of a multiselect, in the order clack keeps them.
func (p *prompt) selected() []string { return slices.Clone(p.picked) }

func (p *prompt) checked(v string) bool { return slices.Contains(p.picked, v) }

// value is the answer: the option under the cursor, or the text.
func (p *prompt) value() string {
	if p.kind == textKind {
		return p.text
	}
	return p.options[p.cursor].value
}

// key handles a key that is not Esc and reports whether the prompt was submitted.
func (p *prompt) key(k tea.KeyMsg) bool {
	p.err = ""
	if p.kind == textKind {
		return p.textKey(k)
	}
	switch k.String() {
	case "up", "k":
		p.cursor = max(p.cursor-1, 0)
	case "down", "j":
		p.cursor = min(p.cursor+1, len(p.options)-1)
	case "home", "g":
		p.cursor = 0
	case "end", "G":
		p.cursor = len(p.options) - 1
	case " ":
		if p.kind == multiKind {
			v := p.options[p.cursor].value
			if p.checked(v) {
				p.picked = slices.DeleteFunc(p.picked, func(x string) bool { return x == v })
			} else {
				p.picked = append(p.picked, v)
			}
		}
	case "a", "i":
		// Like clack's multiselect: "a" selects all, or none when all are selected; "i"
		// inverts the selection.
		if p.kind == multiKind {
			all := k.String() == "a" && len(p.picked) == len(p.options)
			var next []string
			for _, o := range p.options {
				if (k.String() == "a" && !all) || (k.String() == "i" && !p.checked(o.value)) {
					next = append(next, o.value)
				}
			}
			p.picked = next
		}
	case "enter":
		// The multiselects of the ladder flow are required, as in TS.
		if p.kind == multiKind && len(p.selected()) == 0 {
			p.err = "Please select at least one option."
			return false
		}
		return true
	}
	return false
}

func (p *prompt) textKey(k tea.KeyMsg) bool {
	switch k.Type {
	case tea.KeyEnter:
		if p.validate != nil {
			if msg := p.validate(p.text); msg != "" {
				p.err = msg
				return false
			}
		}
		return true
	case tea.KeyBackspace:
		if r := []rune(p.text); len(r) > 0 {
			p.text = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		p.text = ""
	case tea.KeySpace:
		p.text += " "
	case tea.KeyRunes:
		p.text += string(k.Runes)
	}
	return false
}

// view renders the prompt. Accessible mode uses ASCII marks so selection never relies on
// color or on symbols a screen reader skips.
func (p *prompt) view(accessible bool) string {
	var b strings.Builder
	if p.detail != "" && accessible {
		b.WriteString(p.detail + "\n\n")
	}
	if p.header != "" {
		b.WriteString(p.header + "\n\n")
	}
	b.WriteString(p.message + "\n")
	switch p.kind {
	case textKind:
		cursor := "▌"
		if accessible {
			cursor = "_"
		}
		line := p.text + cursor
		if p.text == "" && p.placeholder != "" {
			line = cursor + " (" + p.placeholder + ")"
		}
		b.WriteString("  " + line + "\n")
	default:
		for i, o := range p.options {
			b.WriteString(p.optionLine(i, o, accessible) + "\n")
		}
	}
	if p.err != "" {
		b.WriteString("\n" + p.err + "\n")
	}
	b.WriteString("\n" + p.keys(accessible))
	if p.detail != "" && !accessible {
		b.WriteString("\n\n" + p.detail)
	}
	return b.String()
}

func (p *prompt) optionLine(i int, o option, accessible bool) string {
	active := i == p.cursor
	marker := " "
	if active {
		marker = "›"
		if accessible {
			marker = ">"
		}
	}
	var mark string
	switch {
	case p.kind == multiKind && accessible:
		mark = "[ ]"
		if p.checked(o.value) {
			mark = "[x]"
		}
	case p.kind == multiKind:
		mark = "◻"
		if p.checked(o.value) {
			mark = "◼"
		}
	case accessible:
		mark = "( )"
		if active {
			mark = "(*)"
		}
	default:
		mark = "○"
		if active {
			mark = "●"
		}
	}
	line := marker + " " + mark + " " + o.label
	if active && o.hint != "" {
		line += " (" + o.hint + ")"
	}
	return line
}

func (p *prompt) keys(accessible bool) string {
	var s string
	switch p.kind {
	case multiKind:
		s = "↑/↓: move · space: toggle · a: all · i: invert · enter: confirm"
	case selectKind:
		s = "↑/↓: move · enter: choose"
	default:
		s = "type a value · backspace: delete · ctrl+u: clear · enter: confirm"
	}
	if accessible {
		s = strings.NewReplacer("↑/↓", "up/down", "·", "|").Replace(s)
	}
	return s
}
