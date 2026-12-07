// Package ladder is the model ladder flow of the agi app, ladderFlow in TS src/tui.ts at
// 0.26: pick the agents, the parts, the models per rung, the review rungs and the read guard,
// review the plan and apply it. It drives internal/app only.
//
// The Catalog flow opens it for the model-ladder item through tuicatalog.LadderFlow, which
// this package sets when it is linked in.
package ladder

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/runtimes"
	"github.com/elvisgastelum/agent-config/internal/tiers"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	tuicatalog "github.com/elvisgastelum/agent-config/internal/tui/catalog"
)

func init() { tuicatalog.LadderFlow = Open }

// ComponentLabels names each ladder part, COMPONENT_LABELS in TS src/ops.ts.
var ComponentLabels = map[string]string{
	"agents":        "Ladder agents (read + edit on fast, balanced, deep)",
	"skill":         "Routing skill (when to delegate, how to climb)",
	"instructions":  "Always-on instructions block (CLAUDE.md / AGENTS.md)",
	"read-guard":    "Read guard hook: blocks full reads of large files (Claude Code)",
	"review-models": "Gentle AI review agents on ladder models",
}

// Messages the flow reports after quit, from TS src/tui.ts applyWithConfirm.
const (
	UpToDate    = "Everything is already up to date."
	NothingDone = "Nothing changed."
	Applied     = "Applied"
	RestartHint = "Restart running agent sessions to pick up the new agents. Run `agent-config status` any time; `agent-config uninstall` undoes everything."
)

type stage int

const (
	stRuntimes stage = iota
	stParts
	stModels
	stTierModel
	stTierEffort
	stReviews
	stLens
	stMinLines
	stConfirm
	stDone
)

// state is everything one question of the flow depends on. Esc restores the state saved
// before the last answer, so going back undoes that answer's changes to the configuration.
type state struct {
	stage    stage
	cfg      config.Config
	runtimes []tiers.Runtime
	// rt and tier walk the custom models; lens walks the custom review rungs.
	rt, tier, lens int
	prompt         *prompt
	plan           app.Plan
	// title and lines are the closing view.
	title string
	lines []string
	// detail is the plan under the closing lines (above them in accessible mode).
	detail []string
}

// Flow is the model ladder flow.
type Flow struct {
	env     *tuiapp.Env
	cur     state
	history []state
}

// Open starts the flow over the saved configuration.
func Open(env *tuiapp.Env) tuiapp.Flow {
	f := &Flow{env: env}
	cfg, err := env.App.LoadConfig()
	if err != nil {
		f.cur = state{stage: stDone, title: "Model ladder", lines: []string{"error: " + err.Error()}}
		return f
	}
	f.cur = state{stage: stRuntimes, cfg: cfg}
	f.cur.prompt = f.runtimesPrompt()
	return f
}

// Init implements tuiapp.Flow.
func (f *Flow) Init() tea.Cmd { return nil }

// CapturesInput implements tuiapp.InputCapturer: a text question takes "?" and every rune.
func (f *Flow) CapturesInput() bool {
	return f.cur.stage != stDone && f.cur.prompt != nil && f.cur.prompt.kind == textKind
}

// Update implements tuiapp.Flow.
func (f *Flow) Update(msg tea.Msg) (tuiapp.Flow, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return f, nil
	}
	if f.cur.stage == stDone {
		switch k.String() {
		case "esc", "enter", "q":
			return nil, nil
		}
		return f, nil
	}
	if k.Type == tea.KeyEsc {
		if len(f.history) == 0 {
			return nil, nil
		}
		f.cur = f.history[len(f.history)-1]
		f.history = f.history[:len(f.history)-1]
		f.cur.prompt.err = ""
		return f, nil
	}
	if f.cur.prompt.key(k) {
		f.history = append(f.history, f.snapshot())
		f.answer()
	}
	return f, nil
}

// View implements tuiapp.Flow.
func (f *Flow) View() string {
	if f.cur.stage == stDone {
		parts := []string{f.cur.title, strings.Join(f.cur.lines, "\n")}
		if len(f.cur.detail) > 0 {
			d := strings.Join(f.cur.detail, "\n")
			if f.env.Accessible {
				parts = []string{f.cur.title, d, parts[1]}
			} else {
				parts = append(parts, d)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return "Model ladder\n\n" + f.cur.prompt.view(f.env.Accessible)
}

func (f *Flow) snapshot() state {
	s := f.cur
	s.cfg = cloneConfig(f.cur.cfg)
	s.runtimes = slices.Clone(f.cur.runtimes)
	return s
}

// answer applies the submitted answer to the configuration and moves to the next question.
func (f *Flow) answer() {
	s := &f.cur
	p := s.prompt
	switch s.stage {
	case stRuntimes:
		s.runtimes = nil
		for _, v := range p.selected() {
			s.runtimes = append(s.runtimes, tiers.Runtime(v))
		}
		f.ask(stParts, f.partsPrompt())
	case stParts:
		s.cfg.Components = p.selected()
		f.ask(stModels, f.modelsPrompt())
	case stModels:
		switch p.value() {
		case "recommended":
			for _, r := range s.runtimes {
				s.cfg.Tiers[r] = tiers.DefaultTierMap(r)
			}
		case "custom":
			s.rt, s.tier = 0, 0
			f.ask(stTierModel, f.tierModelPrompt())
			return
		}
		f.afterModels()
	case stTierModel:
		model := strings.TrimSpace(p.value())
		app.SetTier(&s.cfg, s.runtimes[s.rt], tiers.Tiers[s.tier], func(m *tiers.TierModel) { m.Model = model })
		f.ask(stTierEffort, f.tierEffortPrompt())
	case stTierEffort:
		effort := tiers.Effort(p.value())
		app.SetTier(&s.cfg, s.runtimes[s.rt], tiers.Tiers[s.tier], func(m *tiers.TierModel) { m.Effort = effort })
		if s.tier++; s.tier == len(tiers.Tiers) {
			s.rt, s.tier = s.rt+1, 0
		}
		if s.rt == len(s.runtimes) {
			f.afterModels()
			return
		}
		f.ask(stTierModel, f.tierModelPrompt())
	case stReviews:
		if p.value() == "custom" {
			s.lens = 0
			f.ask(stLens, f.lensPrompt())
			return
		}
		f.afterReviews()
	case stLens:
		if s.cfg.ReviewTiers == nil {
			s.cfg.ReviewTiers = map[tiers.ReviewLens]tiers.Tier{}
		}
		s.cfg.ReviewTiers[tiers.ReviewLenses[s.lens]] = tiers.Tier(p.value())
		if s.lens++; s.lens == len(tiers.ReviewLenses) {
			f.afterReviews()
			return
		}
		f.ask(stLens, f.lensPrompt())
	case stMinLines:
		n, _ := strconv.Atoi(p.value())
		s.cfg.MinLines = n
		f.plan()
	case stConfirm:
		if p.value() != "yes" {
			f.finish("Plan", nil, NothingDone)
			return
		}
		f.apply()
	}
}

func (f *Flow) ask(st stage, p *prompt) {
	f.cur.stage, f.cur.prompt = st, p
}

func (f *Flow) afterModels() {
	if slices.Contains(f.cur.cfg.Components, "review-models") {
		f.ask(stReviews, f.reviewsPrompt())
		return
	}
	f.afterReviews()
}

func (f *Flow) afterReviews() {
	if slices.Contains(f.cur.cfg.Components, "read-guard") && slices.Contains(f.cur.runtimes, tiers.Claude) {
		f.ask(stMinLines, newText("Read guard: block whole reads of files with at least how many lines?", "",
			strconv.Itoa(f.cur.cfg.MinLines), validMinLines))
		return
	}
	f.plan()
}

// validMinLines is the TS check: digits only, above zero.
func validMinLines(v string) string {
	n, err := strconv.Atoi(v)
	if v == "" || strings.Trim(v, "0123456789") != "" || err != nil || n <= 0 {
		return "Enter a positive whole number"
	}
	return ""
}

// plan saves the ladder entry at user scope in the flow's configuration and plans it.
func (f *Flow) plan() {
	s := &f.cur
	rts := make([]string, len(s.runtimes))
	for i, r := range s.runtimes {
		rts[i] = string(r)
	}
	plan, err := f.env.App.PlanInstall(&s.cfg, config.LadderItem, app.InstallOptions{Runtimes: rts})
	if err != nil {
		f.fail(err)
		return
	}
	s.plan = plan
	n := len(plan.Changes())
	if n == 0 {
		if _, err := f.env.App.Apply(s.cfg, plan); err != nil {
			f.fail(err)
			return
		}
		f.finish("Plan", f.planLines(), UpToDate)
		return
	}
	p := newSelect(fmt.Sprintf("Apply %d change(s)?", n), []option{{value: "yes", label: "Yes"}, {value: "no", label: "No"}}, "yes")
	p.detail = "Plan\n" + strings.Join(f.planLines(), "\n")
	f.ask(stConfirm, p)
}

func (f *Flow) apply() {
	res, err := f.env.App.Apply(f.cur.cfg, f.cur.plan)
	if err != nil {
		f.fail(err)
		return
	}
	if len(res.Errors) > 0 {
		lines := []string{fmt.Sprintf("%d step(s) failed", len(res.Errors))}
		for _, e := range res.Errors {
			lines = append(lines, fmt.Sprintf("%s (%s): %s", e.Op.Label, f.env.App.Tildify(e.Op.Path), e.Err))
		}
		f.finish("Plan", nil, lines...)
		return
	}
	lines := append(append([]string{Applied}, res.Notes...), RestartHint)
	f.finish("Plan", nil, lines...)
}

// finish shows the closing lines with an optional plan and reports the lines, printed after
// quit. Nothing can be undone from here, so Esc returns to the menu.
func (f *Flow) finish(title string, detail []string, lines ...string) {
	f.env.Report(lines...)
	f.cur = state{stage: stDone, title: title, lines: lines, detail: detail}
	f.history = nil
}

func (f *Flow) fail(err error) {
	msg := "error: " + err.Error()
	f.finish("Model ladder", nil, msg)
}

// planLines is formatPlan in TS src/tui.ts: a runtime header, then one line per op.
func (f *Flow) planLines() []string {
	var lines []string
	last := tiers.Runtime("")
	for _, o := range f.cur.plan.Ops {
		if o.Op.Runtime != last {
			lines = append(lines, tiers.RuntimeLabels[o.Op.Runtime])
			last = o.Op.Runtime
		}
		why := ""
		if o.Reason != "" {
			why = " (" + o.Reason + ")"
		}
		lines = append(lines, fmt.Sprintf("  %-9s %s%s %s", o.Action, o.Op.Label, why, f.env.App.Tildify(o.Op.Path)))
	}
	return lines
}

func (f *Flow) runtimesPrompt() *prompt {
	item, _ := catalog.Lookup(config.LadderItem)
	defaults := catalog.DefaultsFor(item, "", f.env.App.Context(f.cur.cfg), f.env.App.DetectedRuntimes)
	var opts []option
	for _, d := range f.env.App.Detect() {
		hint := "not found"
		if d.Bin || d.Dir {
			hint = "detected"
		}
		opts = append(opts, option{value: string(d.Runtime), label: tiers.RuntimeLabels[d.Runtime], hint: hint})
	}
	initial := make([]string, len(defaults.Runtimes))
	for i, r := range defaults.Runtimes {
		initial[i] = string(r)
	}
	return newMulti("Configure which agents?", opts, initial)
}

func (f *Flow) partsPrompt() *prompt {
	offered := func(c string) bool {
		return slices.ContainsFunc(f.cur.runtimes, func(r tiers.Runtime) bool {
			return slices.Contains(runtimes.Components[r], c)
		})
	}
	var opts []option
	for _, c := range config.Components {
		if offered(c) {
			opts = append(opts, option{value: c, label: ComponentLabels[c]})
		}
	}
	// The saved parts that are offered, in their saved order, as TS filters them.
	var initial []string
	for _, c := range f.cur.cfg.Components {
		if offered(c) {
			initial = append(initial, c)
		}
	}
	return newMulti("Install which parts?", opts, initial)
}

func (f *Flow) modelsPrompt() *prompt {
	var sums []string
	for _, r := range f.cur.runtimes {
		sums = append(sums, string(r)+": "+ladderSummary(f.cur.cfg, r))
	}
	return newSelect("Models for each rung", []option{
		{value: "keep", label: "Keep current", hint: strings.Join(sums, " | ")},
		{value: "recommended", label: "Recommended ladder", hint: "Haiku 5.5 → Sonnet 5.5 → Opus 5.5 (Codex: effort low → high)"},
		{value: "custom", label: "Customize per runtime"},
	}, "keep")
}

// ladderSummary is the models and efforts of one runtime's rungs on one line.
func ladderSummary(cfg config.Config, r tiers.Runtime) string {
	parts := make([]string, 0, len(tiers.Tiers))
	for _, t := range tiers.Tiers {
		m := cfg.Tiers[r][t]
		model := m.Model
		if model == "" {
			model = "session model"
		}
		parts = append(parts, fmt.Sprintf("%s: %s (%s)", t, model, m.Effort))
	}
	return strings.Join(parts, " · ")
}

func (f *Flow) tierModelPrompt() *prompt {
	r, t := f.cur.runtimes[f.cur.rt], tiers.Tiers[f.cur.tier]
	placeholder := "empty = session model"
	if r != tiers.Codex {
		placeholder = tiers.DefaultTierMap(r)[t].Model
	}
	p := newText(fmt.Sprintf("%s — %s", t, tiers.TierLabels[t]), placeholder, f.cur.cfg.Tiers[r][t].Model, nil)
	p.header = tiers.RuntimeLabels[r]
	return p
}

func (f *Flow) tierEffortPrompt() *prompt {
	r, t := f.cur.runtimes[f.cur.rt], tiers.Tiers[f.cur.tier]
	var opts []option
	for _, e := range tiers.Efforts {
		opts = append(opts, option{value: string(e), label: string(e)})
	}
	p := newSelect(fmt.Sprintf("%s reasoning effort", t), opts, string(f.cur.cfg.Tiers[r][t].Effort))
	p.header = tiers.RuntimeLabels[r]
	return p
}

func (f *Flow) reviewsPrompt() *prompt {
	var sums []string
	for _, l := range tiers.ReviewLenses {
		sums = append(sums, fmt.Sprintf("%s: %s", strings.Replace(string(l), "review-", "", 1), f.cur.cfg.ReviewTiers[l]))
	}
	return newSelect("Gentle AI review agents: which rung runs each lens?", []option{
		{value: "keep", label: "Keep", hint: strings.Join(sums, ", ")},
		{value: "custom", label: "Customize per lens"},
	}, "keep")
}

func (f *Flow) lensPrompt() *prompt {
	l := tiers.ReviewLenses[f.cur.lens]
	var opts []option
	for _, t := range tiers.Tiers {
		opts = append(opts, option{value: string(t), label: string(t), hint: tiers.TierLabels[t]})
	}
	return newSelect(string(l), opts, string(f.cur.cfg.ReviewTiers[l]))
}

// cloneConfig copies cfg deeply, so a saved state is not changed by later answers.
func cloneConfig(cfg config.Config) config.Config {
	out := cfg
	out.Components = slices.Clone(cfg.Components)
	out.Tiers = make(map[tiers.Runtime]tiers.TierMap, len(cfg.Tiers))
	for r, tm := range cfg.Tiers {
		c := make(tiers.TierMap, len(tm))
		for t, m := range tm {
			c[t] = m
		}
		out.Tiers[r] = c
	}
	out.ReviewTiers = make(map[tiers.ReviewLens]tiers.Tier, len(cfg.ReviewTiers))
	for l, t := range cfg.ReviewTiers {
		out.ReviewTiers[l] = t
	}
	out.Catalog = make([]config.Entry, len(cfg.Catalog))
	for i, e := range cfg.Catalog {
		e.Runtimes = slices.Clone(e.Runtimes)
		e.Settings = slices.Clone(e.Settings)
		out.Catalog[i] = e
	}
	return out
}
