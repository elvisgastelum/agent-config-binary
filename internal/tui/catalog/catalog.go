// Package tuicatalog is the Catalog and Re-apply flows of the agi app: pick a catalog item,
// answer where, for which agents and its settings, then confirm and apply the plan. Every
// answer goes through internal/app, so the refusals read like the CLI's.
package tuicatalog

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
)

func init() {
	tuiapp.RegisterFlow("catalog", CatalogFlow)
	tuiapp.RegisterFlow("install", ReapplyFlow)
}

// LadderFlow, when set (by the model ladder TUI), opens for the model-ladder item instead of
// the built-in runtimes-only ladder step.
var LadderFlow func(env *tuiapp.Env) tuiapp.Flow

func newSession(env *tuiapp.Env, title string) *session {
	w := &wizard{}
	return &session{env: env, look: look{env: env}, w: w, title: title}
}

// ReapplyFlow writes the saved catalog items again, like a bare `agent-config install`.
func ReapplyFlow(env *tuiapp.Env) tuiapp.Flow {
	s := newSession(env, "Re-apply installed items")
	cfg, err := env.App.LoadConfig()
	if err != nil {
		return s.w.start(s.fail(err))
	}
	plan, err := env.App.PlanInstall(&cfg, "", app.InstallOptions{})
	if err != nil {
		return s.w.start(s.fail(err))
	}
	return s.w.start(s.confirmApply(plan, cfg, plan.Warnings))
}

// CatalogFlow installs or updates one catalog item.
func CatalogFlow(env *tuiapp.Env) tuiapp.Flow {
	s := newSession(env, "Catalog")
	cfg, err := env.App.LoadConfig()
	if err != nil {
		return s.w.start(s.fail(err))
	}
	return s.w.start(s.pickItem(cfg))
}

func (s *session) pickItem(cfg config.Config) outcome {
	items := catalog.Items()
	opts := make([]option, len(items))
	for i, it := range items {
		hint := it.Description
		var scopes []string
		for _, e := range cfg.Catalog {
			if e.Item == it.ID {
				scopes = append(scopes, catalog.ScopeLabel(e.Project))
			}
		}
		if len(scopes) > 0 {
			hint = "installed: " + strings.Join(scopes, ", ")
		}
		opts[i] = option{value: it.ID, label: it.Title, hint: hint}
	}
	p := newSelect(s.look, "Which catalog item?", opts, "")
	return push(p, func() outcome {
		it := items[p.index()]
		s.title = it.Title
		if len(scopesOf(cfg, it)) == 0 {
			return s.itemSteps(it)
		}
		return s.pickAction(it)
	})
}

func scopesOf(cfg config.Config, it catalog.Item) []config.Entry {
	var out []config.Entry
	for _, e := range cfg.Catalog {
		if e.Item == it.ID {
			out = append(out, e)
		}
	}
	return out
}

// pickAction asks install or uninstall for an item that is already installed.
func (s *session) pickAction(it catalog.Item) outcome {
	scope := "user or project scope"
	switch {
	case it.ID == config.LadderItem:
		scope = "agents, parts, models"
	case it.UserOnly:
		scope = "user scope"
	}
	p := newSelect(s.look, it.Title, []option{
		{value: "install", label: "Install or update", hint: scope},
		{value: "uninstall", label: "Uninstall", hint: "remove and restore"},
	}, "install")
	return push(p, func() outcome {
		if p.value() == "uninstall" {
			return done(tuiapp.NotAvailable("Uninstall"))
		}
		return s.itemSteps(it)
	})
}

// itemSteps starts the questions for installing it.
func (s *session) itemSteps(it catalog.Item) outcome {
	if it.ID == config.LadderItem {
		if LadderFlow != nil {
			return done(LadderFlow(s.env))
		}
		return s.ladderAgents(it)
	}
	if it.UserOnly {
		return s.runtimes(it, "")
	}
	p := newSelect(s.look, "Install where?", []option{
		{value: "user", label: "User", hint: "every project, in your home config"},
		{value: "project", label: "Project", hint: "one repository, committed with it"},
	}, "user")
	return push(p, func() outcome {
		if p.value() == "user" {
			return s.runtimes(it, "")
		}
		return s.projectDir(it)
	})
}

// ladderAgents is the built-in model ladder step: only which agents.
func (s *session) ladderAgents(it catalog.Item) outcome {
	cfg, err := s.env.App.LoadConfig()
	if err != nil {
		return s.fail(err)
	}
	def := catalog.DefaultsFor(it, "", s.env.App.Context(cfg), s.env.App.DetectedRuntimes)
	p := newMulti(s.look, "Configure which agents?", s.runtimeOptions(tiers.Runtimes), runtimeNames(def.Runtimes), true)
	return push(p, func() outcome { return s.plan(it, "", p.values(), nil) })
}

// cwd is the directory a relative project is read against.
func (s *session) cwd() string {
	if s.env.App.Cwd != "" {
		return s.env.App.Cwd
	}
	d, _ := os.Getwd()
	return d
}

// resolveDir is the absolute directory typed, which must exist.
func (s *session) resolveDir(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	dir := s.cwd()
	if raw != "" {
		dir = raw
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(s.cwd(), dir)
		}
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	st, err := os.Stat(dir)
	return dir, err == nil && st.IsDir()
}

func (s *session) projectDir(it catalog.Item) outcome {
	validate := func(v string) string {
		if _, ok := s.resolveDir(v); !ok {
			return "Enter an existing directory"
		}
		return ""
	}
	p := newText(s.look, "Project directory", "", s.cwd(), validate)
	return push(p, func() outcome {
		dir, _ := s.resolveDir(p.value())
		return s.runtimes(it, dir)
	})
}

func (s *session) runtimeOptions(rts []tiers.Runtime) []option {
	found := map[tiers.Runtime]bool{}
	for _, d := range s.env.App.Detect() {
		found[d.Runtime] = d.Bin || d.Dir
	}
	opts := make([]option, len(rts))
	for i, rt := range rts {
		hint := "not found"
		if found[rt] {
			hint = "detected"
		}
		opts[i] = option{value: string(rt), label: tiers.RuntimeLabels[rt], hint: hint}
	}
	return opts
}

func runtimeNames(rts []tiers.Runtime) []string {
	out := make([]string, len(rts))
	for i, rt := range rts {
		out[i] = string(rt)
	}
	return out
}

func (s *session) runtimes(it catalog.Item, project string) outcome {
	var supported []tiers.Runtime
	for _, rt := range tiers.Runtimes {
		if it.Supports(rt) {
			supported = append(supported, rt)
		}
	}
	if len(supported) == 1 {
		return s.settings(it, project, runtimeNames(supported), 0, nil)
	}
	cfg, err := s.env.App.LoadConfig()
	if err != nil {
		return s.fail(err)
	}
	def := catalog.DefaultsFor(it, project, s.env.App.Context(cfg), s.env.App.DetectedRuntimes)
	p := newMulti(s.look, "For which agents?", s.runtimeOptions(supported), runtimeNames(def.Runtimes), true)
	return push(p, func() outcome { return s.settings(it, project, p.values(), 0, nil) })
}

// settings asks the item's settings from index i on, then plans.
func (s *session) settings(it catalog.Item, project string, rts []string, i int, vals map[string]string) outcome {
	if i >= len(it.Settings) {
		return s.plan(it, project, rts, vals)
	}
	cfg, err := s.env.App.LoadConfig()
	if err != nil {
		return s.fail(err)
	}
	set := it.Settings[i]
	known := catalog.DefaultsFor(it, project, s.env.App.Context(cfg), s.env.App.DetectedRuntimes).Settings[set.Key]
	message := set.Message
	if known.Source == "discovered" {
		message += " (from your existing config)"
		if project != "" {
			message = set.Message + " (from your user config; written into the repository)"
		}
	}
	initial := known.Value
	if initial == "" {
		initial = set.Default
	}
	step := func(v string) outcome {
		next := map[string]string{}
		for k, x := range vals {
			next[k] = x
		}
		next[set.Flag] = v
		return s.settings(it, project, rts, i+1, next)
	}
	if set.Choices != nil {
		opts := make([]option, len(set.Choices))
		for j, c := range set.Choices {
			opts[j] = option{value: c, label: c}
		}
		if initial == "" {
			initial = set.Choices[0]
		}
		p := newSelect(s.look, message, opts, initial)
		return push(p, func() outcome { return step(p.value()) })
	}
	validate := func(raw string) string {
		if v, ok := set.Normalize(raw); !ok || v == "" {
			return "Enter " + catalog.SettingExample(set)
		}
		return ""
	}
	p := newText(s.look, message, set.Placeholder, initial, validate)
	return push(p, func() outcome { return step(p.value()) })
}

// plan builds the plan the CLI would for these answers, then confirms it.
func (s *session) plan(it catalog.Item, project string, rts []string, settings map[string]string) outcome {
	cfg, err := s.env.App.LoadConfig()
	if err != nil {
		return s.fail(err)
	}
	var warns []string
	o := app.InstallOptions{Runtimes: rts, Settings: settings, Warn: func(w string) {
		w = strings.TrimSuffix(strings.TrimPrefix(w, "agent-config: "), "\n")
		warns = append(warns, w)
	}}
	if project != "" {
		o.Project = &project
	}
	plan, err := s.env.App.PlanInstall(&cfg, it.ID, o)
	if err != nil {
		return s.fail(err)
	}
	return s.confirmApply(plan, cfg, warns)
}
