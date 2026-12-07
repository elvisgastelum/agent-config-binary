package admin

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

const uninstallTitle = "Uninstall"

type uninstallStage int

const (
	stagePick uninstallStage = iota
	stageConfirm
	stageForce
	stageResult
)

// uninstall is the Uninstall menu entry: pick agents, confirm, undo, and offer to remove the
// files the user changed.
type uninstall struct {
	look
	env     *tuiapp.Env
	stage   uninstallStage
	guard   guard
	width   int
	height  int
	multi   *multiPrompt
	confirm *confirmPrompt
	sel     app.Selection
	// lines are the result lines shown so far; each is also reported for after quit.
	lines []string
	// last is the outcome of the latest run, whose restore errors are reported.
	last app.UninstallOutcome
}

// UninstallFlow opens the Uninstall flow (uninstallFlow in TS src/tui.ts).
func UninstallFlow(env *tuiapp.Env) tuiapp.Flow {
	entries, err := env.App.Status()
	if err != nil {
		return tuiapp.TextFlow{Title: uninstallTitle, Lines: []string{"error: " + err.Error()}}
	}
	var installed []tiers.Runtime
	seen := map[tiers.Runtime]bool{}
	for _, e := range entries {
		if r := e.Record.Runtime; !seen[r] {
			seen[r] = true
			installed = append(installed, r)
		}
	}
	if len(installed) == 0 {
		return tuiapp.TextFlow{Title: uninstallTitle, Lines: []string{"Nothing to uninstall."}}
	}
	l := look{env: env}
	opts := make([]choice, len(installed))
	for i, r := range installed {
		opts[i] = choice{value: string(r), label: tiers.RuntimeLabels[r]}
	}
	return &uninstall{look: l, env: env, multi: newMulti(l, "Uninstall from which agents?", opts, true)}
}

// Init implements tuiapp.Flow.
func (f *uninstall) Init() tea.Cmd { return tea.WindowSize() }

// Update implements tuiapp.Flow.
func (f *uninstall) Update(msg tea.Msg) (tuiapp.Flow, tea.Cmd) {
	if f.guard.handle(msg) {
		return f, nil
	}
	if w, ok := msg.(tea.WindowSizeMsg); ok {
		f.width, f.height = w.Width, w.Height
		return f, nil
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok || f.guard.ignores(msg) {
		return f, nil
	}
	var cmd tea.Cmd
	esc := k.String() == "esc"
	switch f.stage {
	case stagePick:
		if esc {
			return nil, nil
		}
		if f.multi.key(k) {
			for _, v := range f.multi.values() {
				f.sel.Runtimes = append(f.sel.Runtimes, tiers.Runtime(v))
			}
			f.confirm = newConfirm(f.look, "Remove agent-config files and restore what they replaced?")
			f.stage = stageConfirm
			cmd = f.guard.disarm()
		}
	case stageConfirm:
		// Esc and No change nothing and return to the menu.
		if esc {
			return nil, nil
		}
		if f.confirm.key(k) {
			if !f.confirm.yes {
				return nil, nil
			}
			cmd = f.first()
		}
	case stageForce:
		// Esc is No: the files stay.
		if esc {
			f.finish()
		} else if f.confirm.key(k) {
			if f.confirm.yes {
				f.forced()
			}
			f.finish()
		}
	case stageResult:
		switch k.String() {
		case "esc", "enter", "q":
			return nil, nil
		}
	}
	return f, cmd
}

// say shows a line and reports it for after quit.
func (f *uninstall) say(line string) {
	f.lines = append(f.lines, line)
	f.env.Report(line)
}

// kept is the number of results whose files were kept because the user changed them.
func kept(o app.UninstallOutcome) int { return len(o.Kept()) }

// first undoes the selection without force and offers to remove the kept files; the command
// it returns arms that question.
func (f *uninstall) first() tea.Cmd {
	out, err := f.env.App.UninstallSelection(f.sel, false)
	if err != nil {
		f.say("error: " + err.Error())
		f.stage = stageResult
		return nil
	}
	f.last = out
	f.say(fmt.Sprintf("Undid %d change(s).", len(out.Results)-kept(out)))
	for _, r := range out.Kept() {
		f.say(fmt.Sprintf("Kept %s: %s", f.env.App.Tildify(r.Record.Path), r.Note))
	}
	if kept(out) == 0 {
		f.finish()
		return nil
	}
	f.confirm = newConfirm(f.look, "Remove the files you changed too?")
	f.stage = stageForce
	return f.guard.disarm()
}

// forced reruns the uninstall with force to remove the kept files.
func (f *uninstall) forced() {
	out, err := f.env.App.UninstallSelection(f.sel, true)
	if err != nil {
		f.say("error: " + err.Error())
		return
	}
	f.last = out
	f.say(fmt.Sprintf("Removed %d more.", len(out.Results)-kept(out)))
}

// finish reports the restore errors of the last run and shows the result view.
func (f *uninstall) finish() {
	for _, e := range f.last.RestoreErrors {
		f.say(fmt.Sprintf("Could not restore %s (%s): %s", e.Op.Label, f.env.App.Tildify(e.Op.Path), e.Err))
	}
	f.stage = stageResult
}

// View implements tuiapp.Flow.
func (f *uninstall) View() string {
	if f.stage == stageConfirm || f.stage == stageForce {
		return questionView(f.env, f.width, f.height, uninstallTitle, f.lines, f.confirm.view())
	}
	var b strings.Builder
	b.WriteString(uninstallTitle + "\n\n")
	if len(f.lines) > 0 {
		b.WriteString(strings.Join(f.lines, "\n") + "\n\n")
	}
	switch f.stage {
	case stagePick:
		b.WriteString(f.multi.view())
	case stageConfirm, stageForce:
		b.WriteString(f.confirm.view())
	}
	return wrapTo(f.env, f.width, strings.TrimRight(b.String(), "\n"))
}
