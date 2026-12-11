package admin

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/handoff/handofftest"
	"github.com/elvisgastelum/agent-config/internal/handoff/upgrade"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
)

const menuText = "What do you want to do?"

// finishSeed materialises the last recorded step of the handoff-project-full golden scenario
// (a TypeScript 0.26 install with project and user items) into the app's sandbox.
func finishSeed(t testing.TB, a *app.App) {
	t.Helper()
	repo, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	group := filepath.Join(repo, "testdata", "golden", "handoff")
	handofftest.Materialise(t, a.Paths().Home(), a.Cwd,
		filepath.Join(group, "handoff-project-full", "09-reapply-commit"), filepath.Join(group, "_blobs"))
}

// skipWindowsFinish skips the tests that seed the recorded TypeScript install.
func skipWindowsFinish(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the seeded handoff-project-full tree (sh wrappers, POSIX records) is not detected as a TypeScript install on Windows: FinishBanner returns nil and the finish banner never shows; the TS-era layout detection has no Windows form (RIG-113)")
	}
}

var finishNow = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

// finishOptions replaces the upgrade seams for the test: git reports status, and the clock is fixed.
func finishOptions(t testing.TB, status string) upgrade.Options {
	t.Helper()
	o := upgrade.Options{Now: finishNow, GitStatus: func(string) (string, error) { return status, nil }}
	prev := UpgradeOptions
	UpgradeOptions = func() upgrade.Options { return o }
	t.Cleanup(func() { UpgradeOptions = prev })
	return o
}

func finishRoots(h *apptest.Harness) []string { return []string{h.Env.Home, h.Env.Project} }

func finishTypeScriptCheck(t testing.TB, a *app.App) (found, failing bool) {
	t.Helper()
	checks, err := a.Doctor()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range checks {
		if c.Name == detect.CheckName {
			found = true
			failing = failing || !c.OK
		}
	}
	return found, failing
}

func TestFinishBannerDecline(t *testing.T) {
	skipWindowsFinish(t)
	for _, key := range []string{"n", "N", "esc"} {
		t.Run(key, func(t *testing.T) {
			finishOptions(t, "")
			h := apptest.Start(t, apptest.Options{Setup: finishSeed})
			h.WaitFor("Finish upgrade", "not taken over yet")
			before := handofftest.Tree(t, finishRoots(h)...)
			h.Press(key)
			h.WaitFor(menuText)
			if after := handofftest.Tree(t, finishRoots(h)...); !maps.Equal(before, after) {
				t.Errorf("declining changed files")
			}
			found, failing := finishTypeScriptCheck(t, h.App)
			if !found || !failing {
				t.Errorf("doctor check %q found=%v failing=%v, want a failing check", detect.CheckName, found, failing)
			}
			if !detect.FindTSInstall(h.App.Paths()).Found() {
				t.Errorf("the TypeScript install is gone")
			}
			h.Press("ctrl+c")
			if code := h.Finish().ExitCode(); code != tuiapp.ExitCancelled {
				t.Errorf("exit code %d, want %d", code, tuiapp.ExitCancelled)
			}
		})
	}
}

func TestFinishPlanDecline(t *testing.T) {
	skipWindowsFinish(t)
	finishOptions(t, "")
	h := apptest.Start(t, apptest.Options{Setup: finishSeed})
	h.WaitFor("Finish upgrade")
	before := handofftest.Tree(t, finishRoots(h)...)
	h.Press("enter")
	h.WaitFor("Finish upgrade from TypeScript agent-config:", "Take over the TypeScript install?", "(y/n)")
	Settle()
	h.Press("esc")
	h.WaitFor(menuText)
	if after := handofftest.Tree(t, finishRoots(h)...); !maps.Equal(before, after) {
		t.Errorf("declining the plan changed files")
	}
	h.Press("ctrl+c")
	if code := h.Finish().ExitCode(); code != tuiapp.ExitCancelled {
		t.Errorf("exit code %d, want %d", code, tuiapp.ExitCancelled)
	}
}

var finishShaRe = regexp.MustCompile(`"sha": "[0-9a-f]{64}"`)

// finishNormalise replaces a sandbox root in the keys and contents of a tree. The manifest's
// sha fields digest files that hold the root, so they differ by sandbox: those files are
// compared in the tree itself.
func finishNormalise(m map[string]string, root string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		v = strings.ReplaceAll(v, root, "<ROOT>")
		if strings.HasSuffix(k, "manifest.json") {
			v = finishShaRe.ReplaceAllString(v, `"sha": "<SHA>"`)
		}
		out[strings.ReplaceAll(k, root, "<ROOT>")] = v
	}
	return out
}

func TestFinishAccept(t *testing.T) {
	skipWindowsFinish(t)
	o := finishOptions(t, "")
	h := apptest.Start(t, apptest.Options{Setup: finishSeed})
	h.WaitFor("Finish upgrade")
	h.Press("enter")
	h.WaitFor("Take over the TypeScript install?", "(y/n)")
	Settle()
	h.Press("y")
	h.WaitFor("Applied")

	if detect.FindTSInstall(h.App.Paths()).Found() {
		t.Errorf("a TypeScript install is still found")
	}
	if _, failing := finishTypeScriptCheck(t, h.App); failing {
		t.Errorf("doctor still fails the %q check", detect.CheckName)
	}
	cfg, err := h.App.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := h.App.BuildPlan(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range plan.Changes() {
		if !strings.HasPrefix(c.Reason, "edited since install") {
			t.Errorf("re-apply after the take-over: %s %s %s (%s)", c.Action, c.Op.Label, c.Op.Path, c.Reason)
		}
	}

	// The engine `agi finish-upgrade --yes` runs, on a second sandbox, leaves the same files.
	env2, a2 := apptest.NewApp(t)
	finishSeed(t, a2)
	plan2, err := upgrade.NewPlan(a2, o)
	if err != nil {
		t.Fatal(err)
	}
	if res := upgrade.Execute(plan2, o); !res.OK() {
		t.Fatalf("direct take-over: %+v", res)
	}
	got := finishNormalise(handofftest.Tree(t, finishRoots(h)...), h.Env.Root)
	want := finishNormalise(handofftest.Tree(t, env2.Home, env2.Project), env2.Root)
	if !maps.Equal(got, want) {
		for k, v := range want {
			if g, ok := got[k]; !ok {
				t.Errorf("missing %s", k)
			} else if g != v {
				t.Errorf("differs %s:\n%s\nwant:\n%s", k, g, v)
			}
		}
		for k := range got {
			if _, ok := want[k]; !ok {
				t.Errorf("extra %s", k)
			}
		}
	}

	h.Press("enter")
	h.WaitFor(menuText)
	h.Press("end", "enter")
	out := h.AfterQuit()
	for _, s := range []string{"Applied", "changed ", "Restart running agent sessions to load the agi hooks.", "Done."} {
		if !strings.Contains(out, s) {
			t.Errorf("after quit lacks %q:\n%s", s, out)
		}
	}
	if code := h.Finish().ExitCode(); code != tuiapp.ExitOK {
		t.Errorf("exit code %d, want %d", code, tuiapp.ExitOK)
	}
}

func TestFinishNoInstall(t *testing.T) {
	h := apptest.Start(t, apptest.Options{})
	h.WaitFor(menuText)
	h.Press("ctrl+c")
	if out := h.AfterQuit(); strings.Contains(out, "Applied") {
		t.Errorf("unexpected output %q", out)
	}
}

// finishCustomCheckout adds a TypeScript checkout outside agi's data directory and its wrapper.
func finishCustomCheckout(t testing.TB, a *app.App) (checkout, wrapper string) {
	t.Helper()
	checkout = filepath.Join(t.TempDir(), "ac-home")
	for name, text := range map[string]string{
		filepath.Join(".git", "HEAD"):    "ref\n",
		"package.json":                   `{"name":"agent-config"}`,
		filepath.Join("dist", "cli.mjs"): "x",
	} {
		p := filepath.Join(checkout, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wrapper = filepath.Join(a.Paths().Home(), ".local", "bin", "agent-config")
	if err := os.MkdirAll(filepath.Dir(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	text := "#!/bin/sh\nexport AGENT_CONFIG_HOME='" + checkout + "'\nexec node '" + checkout + "/dist/cli.mjs' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	return checkout, wrapper
}

func TestFinishCustomCheckout(t *testing.T) {
	skipWindowsFinish(t)
	exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }

	t.Run("clean working tree is deleted whole", func(t *testing.T) {
		finishOptions(t, "")
		var checkout, wrapper string
		h := apptest.Start(t, apptest.Options{Width: 240, Height: 40, Setup: func(t testing.TB, a *app.App) {
			finishSeed(t, a)
			checkout, wrapper = finishCustomCheckout(t, a)
		}})
		h.WaitFor("Finish upgrade")
		h.Press("enter")
		h.WaitFor("delete the git working tree", "(y/n)")
		Settle()
		h.Press("y")
		h.WaitFor("Applied")
		if exists(checkout) || exists(wrapper) {
			t.Errorf("checkout (%v) or wrapper (%v) survived", exists(checkout), exists(wrapper))
		}
		h.Press("enter")
		h.WaitFor(menuText)
		h.Press("ctrl+c")
		h.Finish()
	})

	t.Run("dirty working tree is left", func(t *testing.T) {
		finishOptions(t, " M x\n")
		var checkout, wrapper string
		h := apptest.Start(t, apptest.Options{Width: 240, Height: 40, Setup: func(t testing.TB, a *app.App) {
			finishSeed(t, a)
			checkout, wrapper = finishCustomCheckout(t, a)
		}})
		h.WaitFor("Finish upgrade")
		h.Press("enter")
		h.WaitFor("leave ", "Take over the TypeScript install?", "(y/n)")
		Settle()
		h.Press("y")
		h.WaitFor("Applied", "were left")
		if !exists(checkout) || !exists(wrapper) {
			t.Errorf("checkout (%v) or wrapper (%v) was removed", exists(checkout), exists(wrapper))
		}
		if tsi := detect.FindTSInstall(h.App.Paths()); tsi.TSRecords != 0 || tsi.NodeHooks != 0 {
			t.Errorf("records were not taken over: %+v", tsi)
		}
		h.Press("esc")
		h.WaitFor(menuText)
		h.Press("ctrl+c")
		if out := h.AfterQuit(); !strings.Contains(out, "error: the TypeScript checkout and wrappers were left") {
			t.Errorf("after quit lacks the left-checkout error:\n%s", out)
		}
	})
}

func TestFinishAccessible(t *testing.T) {
	skipWindowsFinish(t)
	finishOptions(t, "")
	h := apptest.Start(t, apptest.Options{Setup: finishSeed, Accessible: true})
	h.WaitFor("Finish upgrade", "Press Enter or y to finish the upgrade now; n or Esc to skip")
	h.Press("?")
	h.WaitFor("Keys")
	h.Press("esc")
	h.Press("n")
	h.WaitFor(menuText)
	h.Press("ctrl+c")
	h.Finish()
}

// finishKey sends a key to the flow like the shell does.
func finishKey(f tuiapp.Flow, k tea.KeyMsg) tuiapp.Flow {
	f, _ = f.Update(k)
	return f
}

// finishArm sends the key and then the arming message its command produces, as the runtime does.
func finishArm(f tuiapp.Flow, k tea.KeyMsg) tuiapp.Flow {
	f, cmd := f.Update(k)
	if cmd != nil {
		f, _ = f.Update(cmd())
	}
	return f
}

func TestFinishPlanScrolls(t *testing.T) {
	skipWindowsFinish(t)
	finishOptions(t, "")
	_, a := apptest.NewApp(t)
	finishSeed(t, a)
	env := &tuiapp.Env{App: a}
	const height = 12
	var f tuiapp.Flow = FinishBanner(env)
	if f == nil {
		t.Fatal("no banner")
	}
	f, _ = f.Update(tea.WindowSizeMsg{Width: 80, Height: height})
	f = finishArm(f, tea.KeyMsg{Type: tea.KeyEnter})
	plan, err := upgrade.NewPlan(a, UpgradeOptions())
	if err != nil {
		t.Fatal(err)
	}
	lines := plan.Lines()
	if len(lines) < height {
		t.Fatalf("the scenario plan has only %d lines", len(lines))
	}
	// The view hard-wraps long paths at any character, so compare with all
	// whitespace removed: the temp dir's length must not decide the result.
	flat := func(s string) string { return strings.Join(strings.Fields(s), "") }
	first, last := flat(lines[0]), flat(lines[len(lines)-1])
	// A last line longer than the window keeps only its end on screen, and its
	// path recurs in earlier lines, so the bottom check reads the scroll
	// indicator: the window must end on the plan's last row.
	atEnd := func(raw string) bool {
		m := regexp.MustCompile(`lines \d+-(\d+) of (\d+);`).FindStringSubmatch(raw)
		return m != nil && m[1] == m[2]
	}
	view := flat(f.View())
	raw := f.View()
	if !strings.Contains(view, first) || strings.Contains(view, last) || !strings.HasSuffix(raw, "Take over the TypeScript install? (y/n)") {
		t.Errorf("top of the plan:\n%s", view)
	}
	if n := strings.Count(raw, "\n") + 1; n > height-4 {
		t.Errorf("the plan view has %d lines, more than the room the shell gives it", n)
	}
	f = finishKey(f, tea.KeyMsg{Type: tea.KeyEnd})
	raw = f.View()
	view = flat(raw)
	if strings.Contains(view, first) || !atEnd(raw) || !strings.HasSuffix(raw, "Take over the TypeScript install? (y/n)") {
		t.Errorf("bottom of the plan:\n%s", view)
	}
	f = finishKey(f, tea.KeyMsg{Type: tea.KeyHome})
	if !strings.Contains(flat(f.View()), first) {
		t.Errorf("home did not scroll back to the top")
	}
}

func TestFinishTypedAheadNeverConfirmsPlan(t *testing.T) {
	skipWindowsFinish(t)
	for _, name := range []string{"yy", "enter enter"} {
		t.Run(name, func(t *testing.T) {
			useArmDelay(t, time.Second)
			finishOptions(t, "")
			h := apptest.Start(t, apptest.Options{Setup: finishSeed})
			h.WaitFor("Finish upgrade", "not taken over yet")
			before := handofftest.Tree(t, finishRoots(h)...)
			if name == "yy" {
				h.TM.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("yy")})
			} else {
				h.Press("enter", "enter")
			}
			h.WaitFor("Take over the TypeScript install?", "(y/n)")
			time.Sleep(100 * time.Millisecond)
			h.Press("y")
			time.Sleep(100 * time.Millisecond)
			if !detect.FindTSInstall(h.App.Paths()).Found() {
				t.Errorf("a key before the confirmation was armed took the install over")
			}
			if after := handofftest.Tree(t, finishRoots(h)...); !maps.Equal(before, after) {
				t.Errorf("files changed before the plan was confirmed")
			}
			h.Press("ctrl+c")
			h.Finish()
		})
	}
}

func TestFinishCustomCheckoutWraps(t *testing.T) {
	skipWindowsFinish(t)
	finishOptions(t, "")
	_, a := apptest.NewApp(t)
	finishSeed(t, a)
	checkout, _ := finishCustomCheckout(t, a)
	var f tuiapp.Flow = FinishBanner(&tuiapp.Env{App: a})
	f, _ = f.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	f = finishKey(f, tea.KeyMsg{Type: tea.KeyEnter})
	out := f.View()
	if !strings.Contains(strings.ReplaceAll(out, "\n", ""), checkout) || !strings.HasSuffix(out, "(y/n)") {
		t.Errorf("the view hides the checkout path %q or (y/n):\n%s", checkout, out)
	}
	for _, l := range strings.Split(out, "\n") {
		if n := len([]rune(l)); n > 80 {
			t.Errorf("line of %d columns: %q", n, l)
		}
	}
	if n := strings.Count(out, "\n") + 1; n > 24-4 {
		t.Errorf("the view has %d lines, more than the room the shell gives it", n)
	}
}
