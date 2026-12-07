package tuiapp

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Tagline is the line under the title, from runTui in TS src/tui.ts.
const Tagline = "Pick abilities from the catalog, such as the model ladder: route reads and edits to the cheapest capable model."

// FixTitle is the fix entry's label, MACFIX_TITLE in TS src/macfix-skill.ts.
const FixTitle = "Fix Claude Code Permissions (MacOS)"

// DefaultEntries is the 0.26 main menu (TS src/tui.ts runTui), in order. Catalog, Re-apply,
// Fix Claude Code, Uninstall and Update open "not available yet" until their tickets plug a
// flow into Open.
func DefaultEntries() []Entry {
	return []Entry{
		{ID: "catalog", Label: "Catalog", Hint: func(*Env) string {
			ids := make([]string, 0)
			for _, it := range catalog.Items() {
				ids = append(ids, it.ID)
			}
			return "install, configure or remove: " + strings.Join(ids, ", ")
		}},
		{ID: "install", Label: "Re-apply installed items", Show: hasSavedCatalog,
			Hint: hint("write the saved catalog items again, e.g. after an update")},
		{ID: "status", Label: "Status", Hint: hint("what is installed and whether it changed"), Open: StatusFlow},
		{ID: "doctor", Label: "Doctor", Hint: hint("check runtimes and prerequisites"), Open: DoctorFlow},
		{ID: "fix-claude", Label: FixTitle, Hint: hint("unblock a Claude Code binary macOS refuses to launch, here or over ssh")},
		{ID: "uninstall", Label: "Uninstall", Hint: hint("remove and restore")},
		{ID: "self-update", Label: "Update agent-config version", Hint: func(*Env) string {
			return "installed v" + version.Version + "; checks GitHub for a newer one"
		}},
		{ID: "reset", Label: "Reset ladder choices",
			Hint: hint("back to the recommended parts and models; keeps installed items"), Open: ResetFlow},
		{ID: "exit", Label: "Exit"},
	}
}

func hint(s string) func(*Env) string { return func(*Env) string { return s } }

// hasSavedCatalog shows Re-apply only when the saved config lists catalog items, as in TS.
func hasSavedCatalog(env *Env) bool {
	cfg, err := env.App.LoadConfig()
	return err == nil && len(cfg.Catalog) > 0
}

// LadderFlow opens the model ladder flow (TS ladderFlow), for the catalog flow's model-ladder
// item. internal/tui/ladder sets it when it is linked in; nil means it is not.
var LadderFlow func(env *Env) Flow

// TextFlow is a read-only view: a title and lines. Esc, Enter or q goes back to the menu.
type TextFlow struct {
	Title string
	Lines []string
}

// Init implements Flow.
func (f TextFlow) Init() tea.Cmd { return nil }

// Update implements Flow.
func (f TextFlow) Update(msg tea.Msg) (Flow, tea.Cmd) {
	if k, ok := msg.(tea.KeyMsg); ok {
		switch k.String() {
		case "esc", "enter", "q":
			return nil, nil
		}
	}
	return f, nil
}

// View implements Flow.
func (f TextFlow) View() string {
	return f.Title + "\n\n" + strings.Join(f.Lines, "\n")
}

// NotAvailable is the view of a menu entry whose flow is not built yet.
func NotAvailable(label string) Flow {
	return TextFlow{Title: label, Lines: []string{
		"Not available yet in this version of agi.",
		"Use the agi command line for now; run agi --help for the commands.",
	}}
}

func errorFlow(title string, err error) Flow {
	return TextFlow{Title: title, Lines: []string{"error: " + err.Error()}}
}

// StatusFlow lists what agent-config installed, like statusFlow in TS src/tui.ts.
func StatusFlow(env *Env) Flow {
	const title = "Installed by agent-config"
	entries, err := env.App.Status()
	if err != nil {
		return errorFlow(title, err)
	}
	if len(entries) == 0 {
		return TextFlow{Title: "Status", Lines: []string{"Nothing installed yet."}}
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		state := fmt.Sprintf("%-8s", e.State)
		if env.Color {
			state = "\x1b[" + stateColor[e.State] + "m" + state + "\x1b[0m"
		}
		lines = append(lines, fmt.Sprintf("%s %-9s %s %s", state, e.Record.Runtime, e.Record.Label,
			env.App.Tildify(e.Record.Path)))
	}
	return TextFlow{Title: title, Lines: lines}
}

var stateColor = map[ops.RecordState]string{ops.StateOK: "32", ops.StateDrifted: "33", ops.StateMissing: "31"}

// DoctorFlow lists the doctor checks, like doctorFlow in TS src/tui.ts.
func DoctorFlow(env *Env) Flow {
	checks, err := env.App.Doctor()
	if err != nil {
		return errorFlow("Doctor", err)
	}
	ok, warn := "✔", "!"
	if env.Accessible {
		ok = "ok"
	}
	lines := make([]string, 0, len(checks))
	for _, c := range checks {
		mark := warn
		if c.OK {
			mark = ok
		}
		lines = append(lines, fmt.Sprintf("%-2s %-18s %s", mark, c.Name, c.Detail))
	}
	return TextFlow{Title: "Doctor", Lines: lines}
}

// ResetMessage is what Reset ladder choices reports, from TS src/tui.ts.
const ResetMessage = "Ladder choices reset. Re-apply installed items to write them."

// ResetFlow puts the ladder choices back to the defaults with app.ResetLadder and keeps the
// catalog, like the TS "reset" choice.
func ResetFlow(env *Env) Flow {
	const title = "Reset ladder choices"
	saved, err := env.App.LoadConfig()
	if err != nil {
		return errorFlow(title, err)
	}
	app.ResetLadder(&saved)
	if err := env.App.SaveConfig(saved); err != nil {
		return errorFlow(title, err)
	}
	env.Report(ResetMessage)
	return TextFlow{Title: title, Lines: []string{ResetMessage}}
}
