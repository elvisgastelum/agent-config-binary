package tuiapp_test

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"

	_ "github.com/elvisgastelum/agent-config/internal/items/continue"
)

func seedCatalog(mutate func(*config.Config)) func(testing.TB, *app.App) {
	return func(t testing.TB, a *app.App) {
		t.Helper()
		cfg := config.Default()
		cfg.Catalog = []config.Entry{{Item: "continue", Runtimes: []tiers.Runtime{"codex"}}}
		if mutate != nil {
			mutate(&cfg)
		}
		if err := a.SaveConfig(cfg); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMenuOrder(t *testing.T) {
	base := []string{"Catalog", "Status", "Doctor", "Fix Claude Code Permissions (MacOS)", "Uninstall",
		"Update agent-config version", "Reset ladder choices", "Exit"}
	withSaved := slices.Insert(slices.Clone(base), 1, "Re-apply installed items")
	tests := []struct {
		name   string
		setup  func(testing.TB, *app.App)
		labels []string
		absent string
	}{
		{"empty home", nil, base, "Re-apply installed items"},
		{"saved catalog", seedCatalog(nil), withSaved, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := apptest.Start(t, apptest.Options{Setup: tt.setup})
			h.WaitFor(tt.labels...)
			out := h.Model.View()
			last := -1
			for _, l := range tt.labels {
				i := strings.Index(out, l)
				if i <= last {
					t.Errorf("%q at %d, want after %d in:\n%s", l, i, last, out)
				}
				last = i
			}
			if tt.absent != "" && strings.Contains(out, tt.absent) {
				t.Errorf("%q must not be shown", tt.absent)
			}
			h.Press("ctrl+c")
			h.Finish()
		})
	}
}

func TestNavigation(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want string
	}{
		{"arrows", []string{"down", "enter"}, "Nothing installed."},
		{"j and k", []string{"j", "j", "k", "enter"}, "Nothing installed."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := apptest.Start(t, apptest.Options{})
			h.Press(tt.keys...)
			h.WaitFor(tt.want)
			h.Press("esc")
			h.WaitFor("What do you want to do?")
			h.Press("ctrl+c")
			h.Finish()
		})
	}
	t.Run("uninstall", func(t *testing.T) {
		h := apptest.Start(t, apptest.Options{})
		h.Press("down", "down", "down", "down", "enter")
		h.WaitFor("Uninstall", "Not available yet")
		h.Press("esc")
		h.WaitFor("What do you want to do?")
		h.Press("ctrl+c")
		h.Finish()
	})
}

func TestExitCodes(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		code  int
		after string
	}{
		{"esc at menu", []string{"esc"}, 130, "Cancelled.\n"},
		{"ctrl+c in flow", []string{"down", "down", "enter", "ctrl+c"}, 130, "Cancelled.\n"},
		{"exit entry", []string{"end", "enter"}, 0, "Done.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := apptest.Start(t, apptest.Options{})
			h.Press(tt.keys...)
			if got := h.Finish().ExitCode(); got != tt.code {
				t.Errorf("exit code = %d, want %d", got, tt.code)
			}
			after := tt.after
			if tt.name == "ctrl+c in flow" {
				// Doctor prints its full text after quit, before the closing line.
				checks, err := h.App.Doctor()
				if err != nil {
					t.Fatal(err)
				}
				after = app.DoctorText(checks) + "\n" + after
			}
			if got := h.AfterQuit(); got != after {
				t.Errorf("after quit = %q, want %q", got, after)
			}
		})
	}
}

func TestHelp(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	h.Press("?")
	h.WaitFor("Keys", "ctrl+c")
	h.Press("?")
	h.WaitFor("What do you want to do?")
	if strings.Contains(h.Model.View(), "Keys") {
		t.Error("help still shown after the second ?")
	}
	h.Press("ctrl+c")
	h.Finish()
}

func TestAccessible(t *testing.T) {
	_, a := apptest.NewApp(t)
	m := tuiapp.New(&tuiapp.Env{App: a, Accessible: true}, nil)
	v := m.View()
	if !strings.Contains(v, "> Catalog") {
		t.Errorf("no > marker in:\n%s", v)
	}
	for _, bad := range []string{"\x1b[", "›"} {
		if strings.Contains(v, bad) {
			t.Errorf("accessible view contains %q", bad)
		}
	}
	h := apptest.Start(t, apptest.Options{Accessible: true})
	h.WaitFor("> Catalog")
	h.Press("ctrl+c")
	h.Finish()
}

func TestMode(t *testing.T) {
	tests := []struct {
		name       string
		env        map[string]string
		accessible bool
		color      bool
	}{
		{"empty", nil, false, true},
		{"ACCESSIBLE=1", map[string]string{"ACCESSIBLE": "1"}, true, false},
		{"ACCESSIBLE=0", map[string]string{"ACCESSIBLE": "0"}, false, true},
		{"TERM=dumb", map[string]string{"TERM": "dumb"}, true, false},
		{"NO_COLOR", map[string]string{"NO_COLOR": "1"}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			acc, color := tuiapp.Mode(func(k string) string { return tt.env[k] })
			if acc != tt.accessible || color != tt.color {
				t.Errorf("Mode = %v, %v; want %v, %v", acc, color, tt.accessible, tt.color)
			}
		})
	}
}

func TestTooSmall(t *testing.T) {
	for _, size := range [][2]int{{79, 24}, {80, 23}} {
		h := apptest.Start(t, apptest.Options{Width: size[0], Height: size[1]})
		h.WaitFor("Terminal too small")
		h.Press("ctrl+c")
		h.Finish()
	}
	h := apptest.Start(t, apptest.Options{Accessible: true, Width: 40, Height: 10})
	h.WaitFor("Catalog")
	if strings.Contains(h.Model.View(), "Terminal too small") {
		t.Error("accessible mode shows the too-small notice")
	}
	h.Press("ctrl+c")
	h.Finish()
}

func TestViewFitsMinimumSize(t *testing.T) {
	long := make([]string, 40)
	for i := range long {
		long[i] = "ok       codex     some status line that is long enough " + strings.Repeat("x", 60)
	}
	entries := []tuiapp.Entry{
		{ID: "long", Label: "Long", Open: func(*tuiapp.Env) tuiapp.Flow { return tuiapp.TextFlow{Title: "Long", Lines: long} }},
		{ID: "exit", Label: "Exit"},
	}
	for _, e := range [][]tuiapp.Entry{nil, entries} {
		h := apptest.Start(t, apptest.Options{Entries: e, Setup: seedCatalog(nil)})
		_, a := apptest.NewApp(t)
		m := tuiapp.New(&tuiapp.Env{App: a}, e)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		check := func(stage string) {
			t.Helper()
			lines := strings.Split(m.View(), "\n")
			if len(lines) > 24 {
				t.Errorf("%s: %d lines, want at most 24", stage, len(lines))
			}
			for _, l := range lines {
				if n := utf8.RuneCountInString(l); n > 80 {
					t.Errorf("%s: %d runes in %q", stage, n, l)
				}
			}
		}
		key := func(k string) { m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
		check("menu")
		key("?")
		check("help")
		key("?")
		if e != nil {
			m.Update(tea.KeyMsg{Type: tea.KeyEnter})
			check("long flow")
		}
		h.Press("ctrl+c")
		h.Finish()
	}
}

func TestResetThenCancel(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedCatalog(func(c *config.Config) { c.MinLines = 999 })})
	h.Press("end", "up", "enter")
	h.WaitFor(tuiapp.ResetMessage)
	h.Press("esc", "ctrl+c")
	if got := h.Finish().ExitCode(); got != 130 {
		t.Errorf("exit code = %d, want 130", got)
	}
	if got, want := h.AfterQuit(), tuiapp.ResetMessage+"\nCancelled.\n"; got != want {
		t.Errorf("after quit = %q, want %q", got, want)
	}
	cfg, err := h.App.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MinLines != config.Default().MinLines || len(cfg.Catalog) != 1 {
		t.Errorf("config after reset: MinLines %d, catalog %d", cfg.MinLines, len(cfg.Catalog))
	}
}

func TestRunExit(t *testing.T) {
	_, a := apptest.NewApp(t)
	var buf bytes.Buffer
	code, err := tuiapp.Run(tuiapp.Options{
		App: a,
		Getenv: func(k string) string {
			if k == "TERM" {
				return "dumb"
			}
			return ""
		},
		In:             strings.NewReader("G\r"),
		Out:            io.Discard,
		Stdout:         &buf,
		ProgramOptions: []tea.ProgramOption{tea.WithoutSignals()},
	})
	if err != nil || code != 0 {
		t.Fatalf("Run = %d, %v", code, err)
	}
	if buf.String() != "Done.\n" {
		t.Errorf("stdout = %q", buf.String())
	}
}
