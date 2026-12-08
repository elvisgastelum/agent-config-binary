package admin

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/selfupdate"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

const updateTitle = "Update agent-config version"

// UpdateOptions are the selfupdate options of the flow; tests point them at a local release.
var UpdateOptions = func(env *tuiapp.Env) selfupdate.Options { return selfupdate.Options{} }

// ReapplyCommand is the child that re-applies the saved configuration with the new binary at exe.
var ReapplyCommand = func(exe string) *exec.Cmd { return exec.Command(exe, "install", "--yes") }

type updateStage int

const (
	updChecking updateStage = iota
	updAsk
	updRunning
	updReapply
	updReapplying
	updDone
)

// checkMsg is the result of the update check.
type checkMsg struct {
	id    uint64
	check selfupdate.Check
}

// runMsg is one message of a running update: a progress line, or the final result.
type runMsg struct {
	id     uint64
	detail string
	res    *selfupdate.Result
}

// update is the Update agent-config version entry (selfUpdateFlow in TS src/tui.ts).
type update struct {
	look
	env  *tuiapp.Env
	opts selfupdate.Options
	// id tags the messages of this flow, so one from an earlier flow is ignored.
	id     uint64
	guard  guard
	width  int
	height int
	stage  updateStage
	check  selfupdate.Check
	// lines are shown; reported ones are also printed after quit.
	lines   []string
	confirm *confirmPrompt
	events  chan runMsg

	mu       sync.Mutex
	finished chan struct{}
}

// updateIDs numbers the update flows.
var updateIDs atomic.Uint64

// UpdateFlow opens the update flow: check, ask, update in this process, offer a re-apply.
func UpdateFlow(env *tuiapp.Env) tuiapp.Flow {
	return &update{look: look{env: env}, env: env, opts: UpdateOptions(env), id: updateIDs.Add(1)}
}

// Init implements tuiapp.Flow.
func (f *update) Init() tea.Cmd {
	opts, id := f.opts, f.id
	return tea.Batch(tea.WindowSize(), func() tea.Msg {
		return checkMsg{id: id, check: selfupdate.CheckForUpdate(context.Background(), opts)}
	})
}

// Close waits for a running update, so quitting never leaves a half-done swap.
func (f *update) Close() {
	f.mu.Lock()
	done := f.finished
	f.mu.Unlock()
	if done != nil {
		<-done
	}
}

// show adds a line to the view; say also reports it for after quit.
func (f *update) show(lines ...string) { f.lines = append(f.lines, lines...) }

func (f *update) say(lines ...string) {
	f.show(lines...)
	f.env.Report(lines...)
}

// Update implements tuiapp.Flow.
func (f *update) Update(msg tea.Msg) (tuiapp.Flow, tea.Cmd) {
	if f.guard.handle(msg) || f.guard.ignores(msg) {
		return f, nil
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		f.width, f.height = msg.Width, msg.Height
	case checkMsg:
		if msg.id != f.id {
			return f, nil
		}
		return f, f.checked(msg.check)
	case runMsg:
		if msg.id != f.id {
			return f, nil
		}
		if msg.res == nil {
			f.show(msg.detail)
			return f, f.next()
		}
		return f, f.ran(*msg.res)
	case tuiapp.ChildDone:
		if msg.Tag != "reapply" {
			return f, nil
		}
		if msg.Err != nil {
			code := -1
			var ee *exec.ExitError
			if errors.As(msg.Err, &ee) {
				code = ee.ExitCode()
			}
			f.say(fmt.Sprintf("Re-applying exited with code %d; run `agent-config install` to retry.", code))
		}
		return f, f.quit()
	case tea.KeyMsg:
		return f.key(msg)
	}
	return f, nil
}

func (f *update) key(k tea.KeyMsg) (tuiapp.Flow, tea.Cmd) {
	esc := k.String() == "esc"
	switch f.stage {
	case updChecking:
		if esc {
			return nil, nil
		}
	case updAsk:
		if esc {
			return nil, nil
		}
		if f.confirm.key(k) {
			if !f.confirm.yes {
				return nil, nil
			}
			return f, f.start()
		}
	case updReapply:
		if esc {
			return f, f.quit()
		}
		if f.confirm.key(k) {
			if !f.confirm.yes {
				return f, f.quit()
			}
			f.stage = updReapplying
			return f, tuiapp.RunChild("reapply", ReapplyCommand(f.check.Install.Executable))
		}
	case updDone:
		switch k.String() {
		case "esc", "enter", "q":
			return nil, nil
		}
	}
	return f, nil
}

// checked decides what the check result needs.
func (f *update) checked(c selfupdate.Check) tea.Cmd {
	f.check = c
	if c.Warning != "" {
		f.say("warning: " + c.Warning)
	}
	switch {
	case c.PackageManaged():
		f.say(c.Summary())
	case !c.Updatable:
		f.say("This copy cannot update itself", c.Summary())
	case !c.NeedsRun():
		f.say(c.Summary())
	case c.Available:
		f.show(fmt.Sprintf("Installed: v%s (%s)", c.Current, c.Channel),
			fmt.Sprintf("Newest:    v%s (%s)", c.Latest, c.Repo), c.Summary())
		f.confirm = newConfirm(f.look, "Update agent-config now?")
		f.stage = updAsk
		return f.guard.disarm()
	default:
		// Only the channel switch is left to save: the CLI does it without asking.
		return f.start()
	}
	f.stage = updDone
	return nil
}

// start runs the update in a goroutine; its progress and result come back as runMsg.
func (f *update) start() tea.Cmd {
	f.stage = updRunning
	f.show("", "Updating…")
	events := make(chan runMsg, 64)
	done := make(chan struct{})
	f.events = events
	f.mu.Lock()
	f.finished = done
	f.mu.Unlock()
	opts, check, id := f.opts, f.check, f.id
	opts.Progress = func(p selfupdate.Progress) {
		if p.Detail != "" {
			events <- runMsg{id: id, detail: p.Detail}
		}
	}
	go func() {
		defer close(done)
		res := selfupdate.Run(context.Background(), check, opts)
		events <- runMsg{id: id, res: &res}
	}()
	return f.next()
}

// next reads the next message of the running update.
func (f *update) next() tea.Cmd {
	events := f.events
	return func() tea.Msg { return <-events }
}

// ran handles the result of the update.
func (f *update) ran(res selfupdate.Result) tea.Cmd {
	f.say(res.Message)
	if res.Warning != "" {
		f.say("warning: " + res.Warning)
	}
	if res.Err != nil || !res.Updated {
		f.stage = updDone
		return nil
	}
	if entries, err := f.env.App.Status(); err == nil && len(entries) > 0 {
		f.confirm = newConfirm(f.look, "Re-apply your saved configuration with the new version (agents, skill, instructions)?")
		f.stage = updReapply
		return f.guard.disarm()
	}
	return f.quit()
}

// quit ends the app after an update: the new version starts on the next run.
func (f *update) quit() tea.Cmd {
	f.stage = updDone
	f.say("Start agent-config again to use the new version.")
	return tuiapp.Quit(tuiapp.ExitOK)
}

// View implements tuiapp.Flow.
func (f *update) View() string {
	if f.stage == updAsk || f.stage == updReapply {
		return questionView(f.env, f.width, f.height, updateTitle, f.lines, f.confirm.view())
	}
	var b strings.Builder
	b.WriteString(updateTitle + "\n\n")
	if f.stage == updChecking {
		b.WriteString("Checking for a new version…")
		return wrapTo(f.env, f.width, b.String())
	}
	if len(f.lines) > 0 {
		b.WriteString(strings.Join(f.lines, "\n") + "\n")
	}
	return wrapTo(f.env, f.width, strings.TrimRight(b.String(), "\n"))
}
