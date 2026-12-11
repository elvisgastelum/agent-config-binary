package admin_test

import (
	"crypto/sha256"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/tui/admin"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"

	_ "github.com/elvisgastelum/agent-config/internal/items/all"
)

const menu = "What do you want to do?"

// seedInstall installs the ladder for claude and codex like `install --runtime claude
// --runtime codex --yes` (01-install), then edits one codex file (02-edit).
func seedInstall(t testing.TB, a *app.App) {
	t.Helper()
	cfg, err := a.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := a.PlanInstall(&cfg, "", app.InstallOptions{Runtimes: []string{"claude", "codex"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Apply(cfg, plan); err != nil {
		t.Fatal(err)
	}
}

func seedEdited(t testing.TB, a *app.App) {
	t.Helper()
	seedInstall(t, a)
	p := filepath.Join(a.Paths().Var("HOME"), ".codex", "agents", "ladder-read-fast.toml")
	if err := os.WriteFile(p, []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree is every file under root with its digest.
func tree(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	out := map[string][32]byte{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		raw, err := os.ReadFile(p)
		out[p] = sha256.Sum256(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// openUninstall opens Uninstall from the menu: it sits three above the last entry.
func openUninstall(h *apptest.Harness) {
	h.WaitFor(menu)
	h.Press("end", "up", "up", "up", "enter")
}

func exitApp(h *apptest.Harness) {
	h.WaitFor(menu)
	h.Press("end", "enter")
}

func TestUninstallGolden(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedEdited})
	openUninstall(h)
	h.WaitFor("Uninstall from which agents?", "Claude Code", "Codex")
	h.Press(" ", "enter") // uncheck Claude Code, the first one
	h.WaitFor("Remove agent-config files and restore what they replaced?", "Yes / No")
	admin.Settle()
	h.Press("y")
	h.WaitFor("Kept", "Remove the files you changed too?")
	h.DiffGoldenIn("cli", "uninstall-runtime-exit-3", "03-uninstall-codex")
	admin.Settle()
	h.Press("y")
	h.WaitFor("Removed")
	h.DiffGoldenIn("cli", "uninstall-runtime-exit-3", "04-uninstall-codex-force")
	h.Press("esc")
	exitApp(h)
	out := h.AfterQuit()
	for _, want := range []string{"Undid ", filepath.FromSlash("Kept ~/.codex/agents/ladder-read-fast.toml"), "Removed 1 more."} {
		if !strings.Contains(out, want) {
			t.Errorf("after quit lacks %q:\n%s", want, out)
		}
	}
	if !strings.HasSuffix(out, "Done.\n") {
		t.Errorf("after quit does not end with Done.:\n%s", out)
	}
}

func TestUninstallDeclineKeepsFiles(t *testing.T) {
	for _, key := range []string{"n", "esc"} {
		t.Run(key, func(t *testing.T) {
			h := apptest.Start(t, apptest.Options{Setup: seedEdited})
			before := tree(t, h.Env.Root)
			openUninstall(h)
			h.WaitFor("Uninstall from which agents?")
			h.Press("enter")
			h.WaitFor("Remove agent-config files")
			admin.Settle()
			h.Press(key)
			h.WaitFor(menu)
			if after := tree(t, h.Env.Root); !maps.Equal(before, after) {
				t.Error("the file tree changed after declining")
			}
			h.Press("ctrl+c")
			if out := h.AfterQuit(); strings.Contains(out, "Undid") {
				t.Errorf("declining reported results:\n%s", out)
			}
		})
	}
}

func TestUninstallDeclineForce(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedEdited})
	openUninstall(h)
	h.WaitFor("Uninstall from which agents?")
	h.Press("enter")
	h.WaitFor("Remove agent-config files")
	admin.Settle()
	h.Press("y")
	h.WaitFor("Remove the files you changed too?")
	admin.Settle()
	h.Press("n")
	h.Press("enter")
	exitApp(h)
	out := h.AfterQuit()
	if !strings.Contains(out, filepath.FromSlash("Kept ~/.codex/agents/ladder-read-fast.toml")) || strings.Contains(out, "Removed") {
		t.Errorf("after quit:\n%s", out)
	}
	b, err := os.ReadFile(filepath.Join(h.Env.Home, ".codex", "agents", "ladder-read-fast.toml"))
	if err != nil || string(b) != "edited\n" {
		t.Errorf("the changed file was not kept: %q, %v", b, err)
	}
}

func TestUninstallNothingInstalled(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	openUninstall(h)
	h.WaitFor("Nothing to uninstall.")
	h.Press("esc")
	exitApp(h)
	h.Finish()
}

func TestUninstallRequiresOne(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedInstall})
	openUninstall(h)
	h.WaitFor("Uninstall from which agents?")
	h.Press("a", "enter") // all off, then submit
	h.WaitFor("Select at least one.")
	h.Press("a")
	h.Press("enter")
	h.WaitFor("Remove agent-config files")
	admin.Settle()
	h.Press("ctrl+c")
	if h.Finish().ExitCode() != 130 {
		t.Error("ctrl+c did not exit 130")
	}
}

func TestUninstallAccessible(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedEdited, Accessible: true})
	openUninstall(h)
	h.WaitFor("[x] Claude Code", "[x] Codex", "> [x]")
	h.Press(" ", "enter")
	h.WaitFor("Yes / No", "> Yes")
	admin.Settle()
	h.Press("enter")
	h.WaitFor("Kept", "> Yes / No")
	admin.Settle()
	h.Press("n")
	h.Press("ctrl+c")
	out := h.AfterQuit()
	if !strings.Contains(out, "Undid") || !strings.HasSuffix(out, "Cancelled.\n") {
		t.Errorf("after quit:\n%s", out)
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("accessible output has escape sequences:\n%q", out)
	}
}

func TestUninstallKeys(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedInstall})
	openUninstall(h)
	h.WaitFor("Uninstall from which agents?")
	h.Press("?")
	h.WaitFor("Keys")
	h.Press("?")
	h.WaitFor("Uninstall from which agents?")
	h.Press("esc")
	h.WaitFor(menu)
	h.Press("end", "up", "up", "up", "enter")
	h.WaitFor("Uninstall from which agents?")
	h.Press("ctrl+c")
	m := h.Finish()
	if m.ExitCode() != 130 {
		t.Errorf("exit code %d, want 130", m.ExitCode())
	}
}

func TestUninstallTypedAheadNeverForces(t *testing.T) {
	h := apptest.Start(t, apptest.Options{Setup: seedEdited})
	openUninstall(h)
	h.WaitFor("Uninstall from which agents?", "Claude Code", "Codex")
	h.Press(" ", "enter")
	h.WaitFor("Remove agent-config files and restore what they replaced?")
	admin.Settle()
	h.TM.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("yy")})
	h.WaitFor("Kept", "Remove the files you changed too?")
	h.DiffGoldenIn("cli", "uninstall-runtime-exit-3", "03-uninstall-codex")
	p := filepath.Join(h.Env.Home, ".codex", "agents", "ladder-read-fast.toml")
	if b, err := os.ReadFile(p); err != nil || string(b) != "edited\n" {
		t.Errorf("the changed file did not stay: %q, %v", b, err)
	}
	h.Press("ctrl+c")
	h.Finish()
}

func TestUninstallQuestionStaysVisible(t *testing.T) {
	_, a := apptest.NewApp(t)
	seedInstall(t, a)
	dir := filepath.Join(a.Paths().Var("HOME"), ".codex", "agents")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) < 10 {
		t.Fatalf("%d codex agents, %v", len(entries), err)
	}
	for _, e := range entries[:10] {
		if err := os.WriteFile(filepath.Join(dir, e.Name()), []byte("edited\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := &tuiapp.Env{App: a}
	var f tuiapp.Flow = admin.UninstallFlow(env)
	f, _ = f.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	// uncheck Claude Code, keep Codex
	f, _ = f.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")})
	f, cmd := f.Update(tea.KeyMsg{Type: tea.KeyEnter})
	f, _ = f.Update(cmd())
	f, cmd = f.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	view := f.View()
	if !strings.Contains(view, "Remove the files you changed too?") || !strings.Contains(view, "Yes") || !strings.Contains(view, "earlier line(s)") {
		t.Errorf("the question is not visible:\n%s", view)
	}
	if n := strings.Count(view, "\n") + 1; n > 24-4 {
		t.Errorf("the view has %d lines, more than the room the shell gives it", n)
	}
	if cmd == nil {
		t.Error("the force question is not guarded")
	}
}
