package tuiapp

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Tagline is the line under the title, from runTui in TS src/tui.ts.
const Tagline = "Pick abilities from the catalog, such as the model ladder: route reads and edits to the cheapest capable model."

// FixTitle is the fix entry's label, MACFIX_TITLE in TS src/macfix-skill.ts.
const FixTitle = "Fix Claude Code Permissions (MacOS)"

// DefaultEntries is the 0.26 main menu (TS src/tui.ts runTui), in order. An entry without
// Open opens the flow registered for its ID (RegisterFlow), else "not available yet".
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

// TextFlow is a read-only view: a title and lines. Esc, Enter or q goes back to the menu. It is
// a Pager: in full-screen mode the shell wraps and scrolls lines that do not fit.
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

// Page implements Pager.
func (f TextFlow) Page() (string, []string) { return f.Title, f.Lines }

// reportedText is a TextFlow whose lines are also printed after quit (Env.Report), as the TS
// clack note leaves the full text in the terminal's scrollback.
func reportedText(env *Env, title, text string) Flow {
	lines := strings.Split(text, "\n")
	env.Report(lines...)
	return TextFlow{Title: title, Lines: lines}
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

// StatusFlow lists what agent-config installed (statusFlow in TS src/tui.ts) with the same
// text as `agi status` (app.StatusText), and prints that text again after quit.
func StatusFlow(env *Env) Flow {
	const title = "Installed by agent-config"
	entries, err := env.App.Status()
	if err != nil {
		return errorFlow(title, err)
	}
	if len(entries) == 0 {
		return reportedText(env, "Status", app.StatusText(nil, env.App.Tildify))
	}
	return reportedText(env, title, app.StatusText(entries, env.App.Tildify))
}

// DoctorFlow lists the doctor checks (doctorFlow in TS src/tui.ts) with the same text as
// `agi doctor` (app.DoctorText), and prints that text again after quit.
func DoctorFlow(env *Env) Flow {
	checks, err := env.App.Doctor()
	if err != nil {
		return errorFlow("Doctor", err)
	}
	return reportedText(env, "Doctor", app.DoctorText(checks))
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
