package tuicatalog

import (
	tea "github.com/charmbracelet/bubbletea"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

// frame is one prompt on the stack and what its answer leads to.
type frame struct {
	p prompt
	// next runs when p is submitted: it pushes the next frame or ends the flow.
	next func() outcome
}

// outcome is where a submitted answer goes: a new frame, or the flow that replaces the wizard.
type outcome struct {
	push *frame
	done tuiapp.Flow
}

func push(p prompt, next func() outcome) outcome { return outcome{push: &frame{p: p, next: next}} }

func done(f tuiapp.Flow) outcome { return outcome{done: f} }

// wizard is a stack of prompts. Esc pops one and restores it as it was left; Esc on the first
// returns to the menu.
type wizard struct {
	stack  []*frame
	height int
}

// start puts the first outcome on the wizard, or returns the flow it ends with.
func (w *wizard) start(o outcome) tuiapp.Flow {
	if o.done != nil {
		return o.done
	}
	w.stack = append(w.stack, o.push)
	return w
}

// Init implements tuiapp.Flow. It asks for the terminal size: the shell sends none when a
// flow opens, and the confirm view fits the plan to the height.
func (w *wizard) Init() tea.Cmd { return tea.WindowSize() }

// CapturesInput implements tuiapp.InputCapturer: true while a text prompt is open.
func (w *wizard) CapturesInput() bool {
	return len(w.stack) > 0 && w.stack[len(w.stack)-1].p.captures()
}

// Update implements tuiapp.Flow.
func (w *wizard) Update(msg tea.Msg) (tuiapp.Flow, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		w.height = m.Height
	case tea.KeyMsg:
		if m.Type == tea.KeyEsc {
			w.stack = w.stack[:len(w.stack)-1]
			if len(w.stack) == 0 {
				return nil, nil
			}
			return w, nil
		}
		top := w.stack[len(w.stack)-1]
		if !top.p.key(m) {
			return w, nil
		}
		o := top.next()
		if o.done != nil {
			return o.done, o.done.Init()
		}
		w.stack = append(w.stack, o.push)
	}
	return w, nil
}

// View implements tuiapp.Flow.
func (w *wizard) View() string { return w.stack[len(w.stack)-1].p.view() }
