// Package apptest is the shared teatest harness for the agi TUI flows.
//
// Start runs the app shell (internal/tui/app) in an isolated sandbox laid out like the golden
// replay (<root>/home, <root>/project, <root>/bin; HOME is <root>/home), so a test drives a
// flow with keys and then calls DiffGolden to compare the resulting config.json and
// manifest.json with testdata/golden/base/<scenario>/<step>, normalised exactly as the golden
// replay does. Differences listed under testdata/differences are logged, not failed.
//
// A typical flow test:
//
//	h := apptest.Start(t, apptest.Options{Setup: seed})
//	h.Press("down", "enter")       // open an entry
//	h.WaitFor("Installed by")      // wait for its view
//	h.Press("esc", "ctrl+c")       // back to the menu, quit
//	h.Finish()                     // the final model: exit code and results
//	h.DiffGolden("continue-user-codex", "01-apply")
//
// No TUI screen goldens exist: parity is checked by config and manifest, and a flow that shows
// CLI text (Status, Doctor) by comparing that text, passed through Normalize, with the step's
// stdout (GoldenText). State and AssertUnchanged check that a flow left both files alone.
package apptest

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/exp/teatest"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/golden"
	"github.com/elvisgastelum/agent-config/internal/paths"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Timeout bounds every wait.
const Timeout = 5 * time.Second

// Options configures Start.
type Options struct {
	// Setup seeds state through the app before the shell starts, such as a saved config or an
	// applied plan; nil means an empty home.
	Setup func(t testing.TB, a *app.App)
	// Entries overrides the default menu.
	Entries []tuiapp.Entry
	// Start opens the shell straight on this flow, without the main menu.
	Start func(env *tuiapp.Env) tuiapp.Flow
	// Accessible starts the shell in accessible mode; Color turns on ANSI styling.
	Accessible bool
	Color      bool
	// Width and Height are the terminal size; zero means 80x24.
	Width, Height int
}

// Harness is one running shell in its sandbox.
type Harness struct {
	T testing.TB
	// Env is the sandbox: Root, Home, Project and Bin.
	Env golden.Env
	// App is the app the shell drives, over Env.Home.
	App *app.App
	// TM is the running teatest model.
	TM *teatest.TestModel
	// Model is the shell under test.
	Model *tuiapp.Model
}

// NewApp builds an app over a fresh sandbox for t: HOME is env.Home and binaries are looked up
// in env.Bin only, so the host machine never leaks into a flow.
func NewApp(t testing.TB) (golden.Env, *app.App) {
	t.Helper()
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	env := golden.Env{Root: root, Home: filepath.Join(root, "home"), Project: filepath.Join(root, "project"),
		Bin: filepath.Join(root, "bin")}
	for _, d := range []string{env.Home, env.Project, env.Bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a := app.New(paths.New(map[string]string{"HOME": env.Home}, paths.Posix(), func() string { return env.Home }))
	a.Cwd = env.Project
	a.LookPath = func(bin string) (string, error) {
		p := filepath.Join(env.Bin, bin)
		if _, err := os.Stat(p); err != nil {
			return "", err
		}
		return p, nil
	}
	return env, a
}

// Start seeds a sandbox with opts.Setup and starts the shell in it.
func Start(t testing.TB, opts Options) *Harness {
	t.Helper()
	env, a := NewApp(t)
	if opts.Setup != nil {
		opts.Setup(t, a)
	}
	w, h := opts.Width, opts.Height
	if w == 0 && h == 0 {
		w, h = tuiapp.MinWidth, tuiapp.MinHeight
	}
	env2 := &tuiapp.Env{App: a, Accessible: opts.Accessible, Color: opts.Color}
	m := tuiapp.New(env2, opts.Entries)
	if opts.Start != nil {
		m = tuiapp.NewStandalone(env2, opts.Start)
	}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(w, h))
	return &Harness{T: t, Env: env, App: a, TM: tm, Model: m}
}

// keys maps key names to messages; any other name is typed as runes.
var keys = map[string]tea.KeyType{
	"enter": tea.KeyEnter, "esc": tea.KeyEsc, "up": tea.KeyUp, "down": tea.KeyDown,
	"ctrl+c": tea.KeyCtrlC, "home": tea.KeyHome, "end": tea.KeyEnd, "tab": tea.KeyTab,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
}

// Press sends each key in order: a name from enter, esc, up, down, ctrl+c, home, end, tab,
// pgup, pgdown, or
// text typed as runes (such as "?" or "j").
func (h *Harness) Press(names ...string) {
	for _, n := range names {
		if k, ok := keys[n]; ok {
			h.TM.Send(tea.KeyMsg{Type: k})
			continue
		}
		h.TM.Send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(n)})
	}
}

// WaitFor waits until the screen output contains every text, and fails the test otherwise.
func (h *Harness) WaitFor(texts ...string) {
	h.T.Helper()
	teatest.WaitFor(h.T, h.TM.Output(), func(b []byte) bool {
		for _, s := range texts {
			if !bytes.Contains(b, []byte(s)) {
				return false
			}
		}
		return true
	}, teatest.WithDuration(Timeout), teatest.WithCheckInterval(5*time.Millisecond))
}

// Finish waits for the shell to quit and returns it, with its exit code and results.
func (h *Harness) Finish() *tuiapp.Model {
	h.T.Helper()
	return h.TM.FinalModel(h.T, teatest.WithFinalTimeout(Timeout)).(*tuiapp.Model)
}

// AfterQuit is what the app prints to stdout after it quits: the results and the closing line.
func (h *Harness) AfterQuit() string {
	h.T.Helper()
	var b strings.Builder
	tuiapp.PrintResults(&b, h.Finish())
	return b.String()
}

// DiffGolden compares the sandbox's config.json and manifest.json with
// testdata/golden/base/<scenario>/<step>, normalised like the golden replay. A difference
// listed in testdata/differences is logged; any other fails the test with a unified diff.
func (h *Harness) DiffGolden(scenario, step string) {
	h.T.Helper()
	for _, d := range Diff(h.T, h.Env, scenario, step) {
		h.T.Error(d)
	}
}

// DiffGoldenIn is DiffGolden for testdata/golden/<group>, such as "cli".
func (h *Harness) DiffGoldenIn(group, scenario, step string) {
	h.T.Helper()
	for _, d := range DiffIn(h.T, h.Env, group, scenario, step) {
		h.T.Error(d)
	}
}

// Diff returns the unlisted differences between the sandbox state of env and the golden step,
// one message each, and logs the listed ones.
func Diff(t testing.TB, env golden.Env, scenario, step string) []string {
	t.Helper()
	return DiffIn(t, env, "base", scenario, step)
}

// DiffIn is Diff for testdata/golden/<group>.
func DiffIn(t testing.TB, env golden.Env, group, scenario, step string) []string {
	t.Helper()
	repo, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	listed, err := golden.LoadDifferences(filepath.Join(repo, "testdata", "differences"))
	if err != nil {
		t.Fatal(err)
	}
	stepDir := filepath.Join(repo, "testdata", "golden", group, scenario, step)
	if _, err := os.Stat(stepDir); err != nil {
		t.Fatalf("golden step: %v", err)
	}
	files := map[string]string{
		"config.json":   filepath.Join(env.Home, ".config", "agent-config", "config.json"),
		"manifest.json": filepath.Join(env.Home, ".local", "state", "agent-config", "manifest.json"),
	}
	produced := map[string]string{}
	for name, p := range files {
		produced[name] = readOptional(t, p)
	}
	norm := normalizer(t, env, produced["config.json"], produced["manifest.json"])
	var out []string
	for _, name := range []string{"config.json", "manifest.json"} {
		want := readOptional(t, filepath.Join(stepDir, name))
		got := norm.Text(produced[name])
		if want == got {
			continue
		}
		key := scenario + "/" + step + "/" + name
		if e, ok := match(listed, key); ok {
			t.Logf("%s differs as listed in %s: %s", key, e.File, e.Reason)
			continue
		}
		out = append(out, key+" differs from the golden:\n"+golden.UnifiedDiff("golden/"+key, "go/"+key, want, got))
	}
	return out
}

// normalizer is the golden replay's normaliser for the sandbox env: stamps learned from texts,
// then every file under Home and Project learned for the manifest's sha fields.
func normalizer(t testing.TB, env golden.Env, texts ...string) *golden.Normalizer {
	t.Helper()
	norm := golden.NewNormalizer(env.Root, "", "", version.Version, "")
	norm.LearnStamps(texts...)
	for _, dir := range []string{env.Home, env.Project} {
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return err
			}
			raw, err := os.ReadFile(p)
			if err == nil {
				norm.Learn(raw)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return norm
}

// Normalize is text, such as a flow's output, normalised like the golden replay normalises a
// step's stdout in the sandbox env.
func Normalize(t testing.TB, env golden.Env, text string) string {
	t.Helper()
	return normalizer(t, env, text).Text(text)
}

// GoldenText is testdata/golden/<group>/<scenario>/<step>/<file>, such as a step's stdout.
func GoldenText(t testing.TB, group, scenario, step, file string) string {
	t.Helper()
	repo, err := golden.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(repo, "testdata", "golden", group, scenario, step, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// State is the raw config.json and manifest.json of a sandbox ("" when missing).
type State struct{ Config, Manifest string }

// State reads the sandbox's config.json and manifest.json.
func (h *Harness) State() State {
	h.T.Helper()
	return State{
		Config:   readOptional(h.T, filepath.Join(h.Env.Home, ".config", "agent-config", "config.json")),
		Manifest: readOptional(h.T, filepath.Join(h.Env.Home, ".local", "state", "agent-config", "manifest.json")),
	}
}

// AssertUnchanged fails the test when config.json or manifest.json differ from before.
func (h *Harness) AssertUnchanged(before State) {
	h.T.Helper()
	after := h.State()
	if after.Config != before.Config {
		h.T.Error("config.json changed:\n" + golden.UnifiedDiff("before/config.json", "after/config.json", before.Config, after.Config))
	}
	if after.Manifest != before.Manifest {
		h.T.Error("manifest.json changed:\n" + golden.UnifiedDiff("before/manifest.json", "after/manifest.json", before.Manifest, after.Manifest))
	}
}

func match(entries []golden.Entry, key string) (golden.Entry, bool) {
	for _, e := range entries {
		if golden.MatchPath(e.Path, key) {
			return e, true
		}
	}
	return golden.Entry{}, false
}

func readOptional(t testing.TB, p string) string {
	t.Helper()
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
