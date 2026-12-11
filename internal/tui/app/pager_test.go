package tuiapp_test

import (
	"fmt"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"

	_ "github.com/elvisgastelum/agent-config/internal/items/all"
)

// seedApply applies a golden scenario's 01-apply (`agent-config install <item> --runtime ...`)
// through the app, as the golden replay does through the CLI.
func seedApply(item string, runtimes ...string) func(testing.TB, *app.App) {
	return func(t testing.TB, a *app.App) {
		t.Helper()
		cfg, err := a.LoadConfig()
		if err != nil {
			t.Fatal(err)
		}
		plan, err := a.PlanInstall(&cfg, item, app.InstallOptions{Runtimes: runtimes})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Apply(cfg, plan); err != nil {
			t.Fatal(err)
		}
	}
}

// Menu keys from the top with a saved catalog: Catalog, Re-apply, Status, Doctor.
var (
	openStatus = []string{"down", "down", "enter"}
	openDoctor = []string{"down", "down", "down", "enter"}
)

// afterQuitText is the after-quit output without the closing "Done." line.
func afterQuitText(t *testing.T, h *apptest.Harness) string {
	t.Helper()
	out := h.AfterQuit()
	text, ok := strings.CutSuffix(out, "Done.\n")
	if !ok {
		t.Fatalf("after quit does not end with Done.: %q", out)
	}
	return text
}

var (
	nodeLine = regexp.MustCompile(`^ok   node +<NODE_VERSION>\n`)
	position = regexp.MustCompile(`^lines (\d+)-(\d+) of (\d+)$`)
)

// page is a full-screen Pager view's text rows (title and position line left out) and its
// position line, "" when the text fits. It fails when the view overflows 80x24.
func page(t *testing.T, view string) (rows []string, pos string) {
	t.Helper()
	return pageIn(t, view, 24)
}

// pageIn is page for a screen height rows tall.
func pageIn(t *testing.T, view string, height int) (rows []string, pos string) {
	t.Helper()
	all := strings.Split(view, "\n")
	if len(all) > height {
		t.Fatalf("%d rows, want at most %d:\n%s", len(all), height, view)
	}
	for _, r := range all {
		if n := utf8.RuneCountInString(r); n > 80 {
			t.Fatalf("%d runes in %q", n, r)
		}
	}
	if strings.Contains(view, "more line(s)") {
		t.Fatalf("view cuts lines:\n%s", view)
	}
	// header, blank, title, blank, rows..., [position], blank, key line
	rows = all[4 : len(all)-2]
	if n := len(rows); n > 0 && position.MatchString(rows[n-1]) {
		return rows[:n-1], rows[n-1]
	}
	return rows, ""
}

// windowsOnlyDoctorLines matches the git bash and sqlite checks the doctor adds on Windows only,
// up to the managed files check every golden carries.
var windowsOnlyDoctorLines = regexp.MustCompile(`(?s)(?:ok|warn)\s+git bash.*?((?:ok|warn)\s+managed files)`)

// windowsGolden maps the Windows screen text to the Linux-recorded golden: the ~\.codex
// separators become ~/.codex and the Windows-only doctor lines are dropped. It is the identity
// on other systems.
func windowsGolden(s string) string {
	if runtime.GOOS != "windows" {
		return s
	}
	return strings.ReplaceAll(windowsOnlyDoctorLines.ReplaceAllString(s, "$1"), `\`, "/")
}

func TestStatusAndDoctorMatchGoldens(t *testing.T) {
	const scenario = "continue-user-codex"
	tests := []struct {
		name, step, title string
		keys              []string
		golden            func(string) string
	}{
		{"status", "03-status", "Installed by agent-config", openStatus, func(s string) string { return s }},
		// Go prints no node line: the listed difference continue-*/05-doctor/stdout in
		// testdata/differences/doctor.yaml.
		{"doctor", "05-doctor", "Doctor", openDoctor, func(s string) string { return nodeLine.ReplaceAllString(s, "") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := apptest.Start(t, apptest.Options{Setup: seedApply("continue", "codex")})
			h.DiffGolden(scenario, "01-apply")
			want := tt.golden(apptest.GoldenText(t, "base", scenario, tt.step, "stdout"))
			h.Press(tt.keys...)
			// "Doctor" is also a menu label: the flow's key line proves the view is open.
			h.WaitFor(tt.title, "esc: back")
			// The text fits: the screen holds every character, long lines wrapped.
			rows, pos := page(t, h.Model.View())
			if pos != "" {
				t.Errorf("short text scrolls: %s", pos)
			}
			if got, w := windowsGolden(apptest.Normalize(t, h.Env, strings.Join(rows, ""))), strings.ReplaceAll(want, "\n", ""); got != w {
				t.Errorf("screen text differs from golden %s:\n%s", tt.step, diff(w, got))
			}
			h.Press("esc", "end", "enter")
			if got := windowsGolden(apptest.Normalize(t, h.Env, afterQuitText(t, h))); got != want {
				t.Errorf("after quit differs from golden %s:\n%s", tt.step, diff(want, got))
			}
		})
	}
}

func diff(want, got string) string {
	return fmt.Sprintf("want:\n%s\ngot:\n%s", want, got)
}

// TestLongStatusScrolls: model-ladder-user-all status is 99 lines, most wider than 80 columns.
// Its golden differs as listed (hooks.yaml: the hook shim line), so it is compared with the
// CLI text, app.StatusText.
func TestLongStatusScrolls(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedApply("model-ladder", "claude", "opencode", "codex", "pi")})
	entries, err := h.App.Status()
	if err != nil {
		t.Fatal(err)
	}
	cli := app.StatusText(entries, h.App.Tildify)
	lines := strings.Split(cli, "\n")
	if len(lines) < 90 {
		t.Fatalf("status has %d lines, want a long one", len(lines))
	}
	h.Press(openStatus...)
	h.WaitFor("Installed by agent-config", "lines 1-17 of ")
	if !strings.Contains(h.Model.View(), "pgup/pgdn: scroll") {
		t.Error("key line does not tell how to scroll")
	}
	_, pos := page(t, h.Model.View())
	m := position.FindStringSubmatch(pos)
	if m == nil {
		t.Fatalf("no position line in:\n%s", h.Model.View())
	}
	total, _ := strconv.Atoi(m[3])
	const window = 17
	// PgDn to the end, keeping each wrapped row by its index: together they are the whole
	// text, every character in order.
	got := make([]string, total)
	for off := 0; ; {
		rows, _ := page(t, h.Model.View())
		copy(got[off:], rows)
		if off == total-window {
			break
		}
		off = min(off+window, total-window)
		h.Press("pgdown")
		h.WaitFor(fmt.Sprintf("lines %d-%d of %d", off+1, off+window, total))
	}
	if strings.Join(got, "") != strings.Join(lines, "") {
		t.Errorf("paging down did not show the whole status text:\n%s", diff(strings.Join(lines, "|"), strings.Join(got, "|")))
	}
	if rows, _ := page(t, h.Model.View()); !strings.HasSuffix(strings.Join(rows, ""), lines[len(lines)-1]) {
		t.Errorf("the last page does not end with the last line:\n%s", h.Model.View())
	}
	h.Press("esc", "end", "enter")
	if got := afterQuitText(t, h); got != cli+"\n" {
		t.Errorf("after quit differs from the CLI text:\n%s", diff(cli+"\n", got))
	}
}

// numbered is a TextFlow of n lines "line 1" ... "line n" behind the first menu entry.
func numbered(n int) []tuiapp.Entry {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("line %d", i+1)
	}
	return []tuiapp.Entry{
		{ID: "long", Label: "Long", Open: func(*tuiapp.Env) tuiapp.Flow { return tuiapp.TextFlow{Title: "Long", Lines: lines} }},
		{ID: "exit", Label: "Exit"},
	}
}

func key(k string) tea.KeyMsg {
	types := map[string]tea.KeyType{"up": tea.KeyUp, "down": tea.KeyDown, "pgup": tea.KeyPgUp,
		"pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd, "esc": tea.KeyEsc,
		"enter": tea.KeyEnter, "ctrl+c": tea.KeyCtrlC}
	if t, ok := types[k]; ok {
		return tea.KeyMsg{Type: t}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
}

func TestPagerKeys(t *testing.T) {
	_, a := apptest.NewApp(t)
	m := tuiapp.New(&tuiapp.Env{App: a}, numbered(100))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(key("enter"))
	steps := []struct{ key, want string }{
		{"", "lines 1-17 of 100"},
		{"up", "lines 1-17 of 100"},
		{"down", "lines 2-18 of 100"},
		{"j", "lines 3-19 of 100"},
		{"k", "lines 2-18 of 100"},
		{"pgdown", "lines 19-35 of 100"},
		{"pgup", "lines 2-18 of 100"},
		{"G", "lines 84-100 of 100"},
		{"j", "lines 84-100 of 100"},
		{"pgdown", "lines 84-100 of 100"},
		{"g", "lines 1-17 of 100"},
		{"end", "lines 84-100 of 100"},
		{"?", ""},
		{"?", "lines 84-100 of 100"},
		{"home", "lines 1-17 of 100"},
		{"jjj", "lines 4-20 of 100"},
	}
	for _, s := range steps {
		if s.key != "" {
			m.Update(key(s.key))
		}
		_, pos := page(t, m.View())
		if s.want == "" {
			if !strings.Contains(m.View(), "Keys") {
				t.Errorf("after %q: help not shown", s.key)
			}
			continue
		}
		if pos != s.want {
			t.Errorf("after %q: position %q, want %q", s.key, pos, s.want)
		}
	}
	if rows, _ := page(t, m.View()); rows[0] != "line 4" || rows[len(rows)-1] != "line 20" {
		t.Errorf("page shows %q..%q, want line 4..line 20", rows[0], rows[len(rows)-1])
	}
	// A resize keeps the view inside the text.
	m.Update(key("G"))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	if _, pos := pageIn(t, m.View(), 40); pos != "lines 68-100 of 100" {
		t.Errorf("after resize: %q", pos)
	}
	// Esc goes back to the menu; opening the view again starts at the top.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(key("esc"))
	if !strings.Contains(m.View(), "What do you want to do?") {
		t.Fatalf("esc did not go back:\n%s", m.View())
	}
	m.Update(key("enter"))
	if _, pos := page(t, m.View()); pos != "lines 1-17 of 100" {
		t.Errorf("reopened at %q", pos)
	}
	m.Update(key("ctrl+c"))
	if m.ExitCode() != tuiapp.ExitCancelled {
		t.Errorf("ctrl+c exit code = %d", m.ExitCode())
	}
}

func TestPagerWrapsWithoutLosingCharacters(t *testing.T) {
	long := strings.Repeat("abcdefghij ", 25) + "end"
	_, a := apptest.NewApp(t)
	entries := []tuiapp.Entry{{ID: "w", Label: "Wide", Open: func(*tuiapp.Env) tuiapp.Flow {
		return tuiapp.TextFlow{Title: "Wide", Lines: []string{long, "short"}}
	}}}
	m := tuiapp.New(&tuiapp.Env{App: a}, entries)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(key("enter"))
	rows, pos := page(t, m.View())
	if pos != "" || len(rows) != 5 {
		t.Fatalf("rows %q, position %q; want 5 rows, no position", rows, pos)
	}
	if got := strings.Join(rows[:4], ""); got != long {
		t.Errorf("wrapped rows %q, want %q", got, long)
	}
}

// TestPagerAccessible: accessible mode prints the whole text, unwrapped and unpaged, and the
// scroll keys do nothing.
func TestPagerAccessible(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Accessible: true, Entries: numbered(100)})
	h.Press("enter")
	h.WaitFor("line 100")
	h.Press("G", "pgdown")
	h.Press("?")
	h.WaitFor("Keys")
	h.Press("?", "esc")
	h.WaitFor("What do you want to do?")
	h.Press("enter")
	h.WaitFor("line 100")
	v := h.Model.View()
	for _, want := range []string{"line 1\n", "line 100", "esc: back | ?: help | ctrl+c: quit"} {
		if !strings.Contains(v, want) {
			t.Errorf("accessible view lacks %q", want)
		}
	}
	if position.MatchString(v) || strings.Contains(v, "lines 1-") || strings.Contains(v, "more line(s)") {
		t.Errorf("accessible view pages:\n%s", v)
	}
	h.Press("ctrl+c")
	if code := h.Finish().ExitCode(); code != tuiapp.ExitCancelled {
		t.Errorf("exit code = %d, want 130", code)
	}
}
