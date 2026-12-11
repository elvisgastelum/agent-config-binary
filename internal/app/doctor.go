package app

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"

	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
)

// Check is one doctor line.
type Check = manifest.Check

// DoctorEnv is what a doctor check reads.
type DoctorEnv struct {
	App *App
	// Config is the saved configuration.
	Config config.Config
	// Status is every installed record with its state.
	Status []StatusEntry
	// Records is the manifest records.
	Records []*manifest.Record
}

// CheckFunc produces the doctor lines of one check; it may return none.
type CheckFunc func(env DoctorEnv) ([]Check, error)

// Doctor check order, from the TypeScript 0.26 doctor. Lower runs first.
const (
	// OrderNode is the "node" line; it is not registered here, the CLI makes it for parity.
	OrderNode = 100
	// OrderRuntimes is one line per runtime.
	OrderRuntimes = 200
	// OrderCodexMultiAgent is the Codex multi_agent line.
	OrderCodexMultiAgent = 300
	// OrderPiSubagents is the Pi subagents line.
	OrderPiSubagents = 400
	// OrderInstallLocation is reserved for self-update's install location line.
	OrderInstallLocation = 500
	// OrderGentleAI is the gentle-ai line.
	OrderGentleAI = 600
	// OrderGitBash is the git bash line; Windows only (RIG-107).
	OrderGitBash = 650
	// OrderSQLite is the sqlite line; Windows only (RIG-107).
	OrderSQLite = 660
	// OrderManagedFiles is the managed files line.
	OrderManagedFiles = 700
	// OrderInstalledVersion is the installed version line.
	OrderInstalledVersion = 800
	// OrderProjectHooks is the project hooks lines.
	OrderProjectHooks = 900
	// OrderHandoff is the TypeScript install line; it runs last.
	OrderHandoff = 1000
)

type registeredCheck struct {
	name  string
	order int
	fn    CheckFunc
}

var checks []registeredCheck

// RegisterCheck adds a doctor check. Checks run by ascending order, ties in registration
// order. It panics on an empty name, a nil fn or a duplicate name.
func RegisterCheck(name string, order int, fn CheckFunc) {
	if name == "" {
		panic("app: check with empty name")
	}
	if fn == nil {
		panic("app: check " + name + " has no func")
	}
	if slices.ContainsFunc(checks, func(c registeredCheck) bool { return c.name == name }) {
		panic("app: duplicate check " + name)
	}
	checks = append(checks, registeredCheck{name: name, order: order, fn: fn})
}

// Doctor runs every registered check and concatenates their lines.
func (a *App) Doctor() ([]Check, error) {
	cfg, err := a.LoadConfig()
	if err != nil {
		return nil, err
	}
	status, err := a.Status()
	if err != nil {
		return nil, err
	}
	records := make([]*manifest.Record, 0, len(status))
	for _, s := range status {
		records = append(records, s.Record)
	}
	env := DoctorEnv{App: a, Config: cfg, Status: status, Records: records}
	sorted := slices.Clone(checks)
	if a.goos() == "windows" {
		sorted = append(sorted, windowsChecks...)
	}
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].order < sorted[j].order })
	var out []Check
	for _, c := range sorted {
		lines, err := c.fn(env)
		if err != nil {
			return nil, err
		}
		out = append(out, lines...)
	}
	return out, nil
}

var multiAgentRe = regexp.MustCompile(`(?m)^\s*multi_agent\s*=\s*true`)
var piSubagentRe = regexp.MustCompile(`subagent|gentle-pi`)

func init() {
	RegisterCheck(detect.CheckName, OrderHandoff, func(env DoctorEnv) ([]Check, error) {
		t := detect.FindTSInstall(env.App.Paths())
		if !t.Found() {
			return nil, nil
		}
		return []Check{{Name: detect.CheckName, OK: false, Detail: t.Summary(env.App.Tildify) + "; run `" + detect.FinishCommand + "`"}}, nil
	})
	RegisterCheck("runtimes", OrderRuntimes, func(env DoctorEnv) ([]Check, error) {
		var out []Check
		for _, d := range env.App.Detect() {
			installed := d.Bin || d.Dir
			detail := "not installed"
			if installed {
				cli := "cli not on PATH"
				if d.Bin {
					cli = "cli on PATH"
				}
				detail = cli + ", " + env.App.Tildify(env.App.Paths().RuntimeDir(d.Runtime))
			}
			out = append(out, Check{Name: string(d.Runtime), OK: installed, Detail: detail})
		}
		return out, nil
	})
	RegisterCheck("codex multi_agent", OrderCodexMultiAgent, func(env DoctorEnv) ([]Check, error) {
		data, err := os.ReadFile(filepath.Join(env.App.Paths().CodexDir(), "config.toml"))
		if err != nil {
			if os.IsNotExist(err) {
				return nil, nil
			}
			return nil, err
		}
		enabled := multiAgentRe.Match(data)
		detail := "add `multi_agent = true` under [features] in ~/.codex/config.toml so Codex can spawn ladder agents"
		if enabled {
			detail = "enabled"
		}
		return []Check{{Name: "codex multi_agent", OK: enabled, Detail: detail}}, nil
	})
	RegisterCheck("pi subagents", OrderPiSubagents, func(env DoctorEnv) ([]Check, error) {
		dir := env.App.Paths().PiDir()
		if _, err := os.Stat(dir); err != nil {
			return nil, nil
		}
		text, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
		found := piSubagentRe.Match(text)
		if !found {
			_, err := os.Stat(filepath.Join(dir, "subagents.json"))
			found = err == nil
		}
		detail := "install a Pi subagent extension (for example gentle-pi) so Pi can call ladder agents"
		if found {
			detail = "subagent support found"
		}
		return []Check{{Name: "pi subagents", OK: found, Detail: detail}}, nil
	})
	RegisterCheck("gentle-ai", OrderGentleAI, func(env DoctorEnv) ([]Check, error) {
		detail := "not installed (review-models skips)"
		if _, err := env.App.lookPath("gentle-ai"); err == nil {
			detail = "installed (review-models applies)"
		}
		return []Check{{Name: "gentle-ai", OK: true, Detail: detail}}, nil
	})
	RegisterCheck("managed files", OrderManagedFiles, func(env DoctorEnv) ([]Check, error) {
		drifted := 0
		for _, s := range env.Status {
			if s.State != ops.StateOK {
				drifted++
			}
		}
		detail := "all as installed"
		if drifted > 0 {
			detail = fmt.Sprintf("%d changed or missing (often `gentle-ai sync` resetting review models); run `agent-config install` to reapply", drifted)
		}
		return []Check{{Name: "managed files", OK: drifted == 0, Detail: detail}}, nil
	})
	RegisterCheck("installed version", OrderInstalledVersion, func(env DoctorEnv) ([]Check, error) {
		return []Check{manifest.InstalledVersionCheck(env.Records, env.App.Version())}, nil
	})
	RegisterCheck("project hooks", OrderProjectHooks, func(env DoctorEnv) ([]Check, error) {
		// One project reached by two spellings (macOS temp dirs are /var/... and
		// /private/var/...) is checked once, under the first spelling.
		var dirs, seen []string
		add := func(dir string) {
			real := dir
			if r, err := filepath.EvalSymlinks(dir); err == nil {
				real = r
			}
			if !slices.Contains(seen, real) {
				seen = append(seen, real)
				dirs = append(dirs, dir)
			}
		}
		cwd := env.App.Cwd
		if cwd == "" {
			cwd, _ = os.Getwd()
		}
		if cwd != "" {
			add(cwd)
		}
		for _, e := range env.Config.Catalog {
			if e.Project != "" {
				add(e.Project)
			}
		}
		var out []Check
		for _, dir := range dirs {
			w, err := hookcmd.CheckProjectHooks(dir, env.App.LookPath)
			if err != nil {
				out = append(out, Check{Name: "project hooks", OK: false, Detail: err.Error()})
				continue
			}
			if w != nil {
				out = append(out, Check{Name: "project hooks", OK: false, Detail: w.Message})
			}
		}
		return out, nil
	})
}
