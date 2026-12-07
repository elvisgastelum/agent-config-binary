package admin

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/handoff/upgrade"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

func init() { tuiapp.RegisterStartFlow(FinishBanner) }

// UpgradeOptions are the seams the Finish upgrade flow plans and runs the take-over with;
// tests replace it to fake git. The zero value is the real system.
var UpgradeOptions = func() upgrade.Options { return upgrade.Options{} }

const finishTitle = "Finish upgrade"

type finishStage int

const (
	finishBanner finishStage = iota
	finishPlanView
	finishRunning
	finishText // a message or the result: Enter, Esc or q goes back
)

// finishDoneMsg carries the result of a take-over to the flow.
type finishDoneMsg struct{ res upgrade.Result }

// finishFlow is the Finish upgrade banner and the take-over it offers. Nothing is written until
// the user confirms the plan.
type finishFlow struct {
	env     *tuiapp.Env
	install detect.TSInstall
	stage   finishStage
	plan    *upgrade.Plan
	lines   []string // the text stage
	offset  int      // first plan line shown
	height  int
	width   int
	guard   guard

	// done is closed when a running take-over returns; res is set before that.
	done     chan struct{}
	res      upgrade.Result
	reported bool
}

// FinishBanner is the start flow that offers to take over a TypeScript agent-config install;
// it is nil, so the menu shows at once, when there is none.
func FinishBanner(env *tuiapp.Env) tuiapp.Flow {
	t := detect.FindTSInstall(env.App.Paths())
	if !t.Found() {
		return nil
	}
	return &finishFlow{env: env, install: t}
}

// Init implements tuiapp.Flow.
func (f *finishFlow) Init() tea.Cmd { return tea.WindowSize() }

// Close implements tuiapp.Closer: a take-over in progress finishes before the app quits, so
// Ctrl+C never leaves it half done. Its report is kept for the lines printed after quit.
func (f *finishFlow) Close() {
	if f.done == nil {
		return
	}
	<-f.done
	f.finishReport(f.res)
}

// Update implements tuiapp.Flow.
func (f *finishFlow) Update(msg tea.Msg) (tuiapp.Flow, tea.Cmd) {
	if f.guard.handle(msg) || f.guard.ignores(msg) {
		return f, nil
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		f.width, f.height = msg.Width, msg.Height
		f.clamp()
	case finishDoneMsg:
		f.done = nil
		f.finishReport(msg.res)
		f.stage = finishText
		f.lines = f.reportLines(msg.res)
	case tea.KeyMsg:
		return f.key(msg.String())
	}
	return f, nil
}

func (f *finishFlow) key(k string) (tuiapp.Flow, tea.Cmd) {
	switch f.stage {
	case finishBanner:
		switch k {
		case "n", "N", "esc":
			return nil, nil
		case "enter", "y", "Y":
			if f.openPlan() {
				return f, f.guard.disarm()
			}
		}
	case finishPlanView:
		switch k {
		case "n", "N", "esc":
			return nil, nil
		case "y", "Y":
			return f, f.run()
		case "up", "k":
			f.offset--
		case "down", "j":
			f.offset++
		case "pgup":
			f.offset -= f.window()
		case "pgdown":
			f.offset += f.window()
		case "home":
			f.offset = 0
		case "end":
			f.offset = len(f.rows())
		}
		f.clamp()
	case finishText:
		switch k {
		case "enter", "esc", "q":
			return nil, nil
		}
	}
	return f, nil
}

// openPlan builds the plan: a message when there is none or it failed, else the plan view,
// which it reports.
func (f *finishFlow) openPlan() bool {
	plan, err := upgrade.NewPlan(f.env.App, UpgradeOptions())
	switch {
	case err != nil:
		f.stage, f.lines = finishText, []string{"error: " + err.Error()}
		f.env.Report(f.lines...)
	case plan.Empty():
		f.stage, f.lines = finishText, []string{"Nothing to take over: no TypeScript agent-config install was found."}
	default:
		f.stage, f.plan, f.offset = finishPlanView, plan, 0
		return true
	}
	return false
}

// run starts the take-over in the background.
func (f *finishFlow) run() tea.Cmd {
	f.stage = finishRunning
	done, plan, opts := make(chan struct{}), f.plan, UpgradeOptions()
	f.done = done
	return func() tea.Msg {
		res := upgrade.Execute(plan, opts)
		f.res = res
		close(done)
		return finishDoneMsg{res: res}
	}
}

// reportLines is what the take-over says: the report's Out lines, then its Err messages, one
// line each.
func (f *finishFlow) reportLines(res upgrade.Result) []string {
	rep := res.Report(f.env.App.Tildify)
	lines := append([]string(nil), rep.Out...)
	for _, e := range rep.Err {
		lines = append(lines, strings.Split(e, "\n")...)
	}
	return lines
}

// finishReport prints the result lines after quit, once.
func (f *finishFlow) finishReport(res upgrade.Result) {
	if f.reported {
		return
	}
	f.reported = true
	f.env.Report(f.reportLines(res)...)
}

// rows are the plan lines as shown: indented and wrapped to the width.
func (f *finishFlow) rows() []string {
	var out []string
	for _, l := range f.plan.Lines() {
		out = append(out, strings.Split(wrapTo(f.env, f.width, "  "+l), "\n")...)
	}
	return out
}

// heading and confirmation are the wrapped lines that stay around the plan window.
func (f *finishFlow) heading() []string {
	return strings.Split(wrapTo(f.env, f.width, "Finish upgrade from TypeScript agent-config:"), "\n")
}

func (f *finishFlow) confirmation() []string {
	return strings.Split(wrapTo(f.env, f.width, f.plan.Confirmation()+" (y/n)"), "\n")
}

// scrollNote is the line that tells which rows show.
func (f *finishFlow) scrollNote(from, to, n int) []string {
	note := "  (lines " + strconv.Itoa(from) + "-" + strconv.Itoa(to) + " of " + strconv.Itoa(n) + "; up/down, pgup/pgdown scroll)"
	return strings.Split(wrapTo(f.env, f.width, note), "\n")
}

// window is how many plan rows fit beside the heading, scroll note, blank line and
// confirmation; all of them when they fit.
func (f *finishFlow) window() int {
	if f.plan == nil {
		return 0
	}
	n := len(f.rows())
	if f.env.Accessible || f.height <= 0 {
		return n
	}
	room := f.height - 4 // the shell's header, blank lines and key line
	around := len(f.heading()) + 1 + len(f.confirmation())
	if n+around <= room {
		return n
	}
	return max(room-around-len(f.scrollNote(n, n, n)), 1)
}

func (f *finishFlow) clamp() {
	if f.plan == nil {
		return
	}
	f.offset = max(min(f.offset, len(f.rows())-f.window()), 0)
}

// View implements tuiapp.Flow.
func (f *finishFlow) View() string {
	switch f.stage {
	case finishBanner:
		return wrapTo(f.env, f.width, finishTitle+"\n\n"+
			"A TypeScript agent-config install is not taken over yet ("+f.install.Summary(f.env.App.Tildify)+").\n\n"+
			"Press Enter or y to finish the upgrade now; n or Esc to skip (nothing is changed).")
	case finishPlanView:
		return f.planView()
	case finishRunning:
		dots := "…"
		if f.env.Accessible {
			dots = "..."
		}
		return finishTitle + "\n\nFinishing the upgrade" + dots
	}
	return wrapTo(f.env, f.width, finishTitle+"\n\n"+strings.Join(f.lines, "\n"))
}

func (f *finishFlow) planView() string {
	all := f.rows()
	w := f.window()
	var b strings.Builder
	b.WriteString(strings.Join(f.heading(), "\n") + "\n")
	end := min(f.offset+w, len(all))
	for _, l := range all[f.offset:end] {
		b.WriteString(l + "\n")
	}
	if w < len(all) {
		b.WriteString(strings.Join(f.scrollNote(f.offset+1, end, len(all)), "\n") + "\n")
	}
	b.WriteString("\n" + strings.Join(f.confirmation(), "\n"))
	return b.String()
}
