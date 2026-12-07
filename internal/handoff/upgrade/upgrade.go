// Package upgrade takes over a TypeScript agent-config 0.26 install: `agi finish-upgrade`
// (decisions cutover and hand-off; findings 3, 5 and 27). It is the layer the CLI and the TUI
// share, in four calls:
//
//   - NewPlan reads what is on disk and says what the take-over would do. It changes nothing,
//     so it is also the dry run.
//   - Plan.Confirmation says what the caller must ask before Execute, and Plan.Lines lists it.
//   - Execute runs the plan.
//   - Result says what happened.
//
// Execute is all-or-nothing up to the last step. It first copies the manifest and the
// configuration aside (Result.BackupDir) and snapshots every file the take-over may write,
// then rewrites the formats TypeScript 0.26 converts only in memory, swaps the node hook
// entries for their agi entries, removes the installed .mjs hooks and statusline.sh, and
// re-applies every scope. When any of that fails, every touched file, the manifest and the
// configuration are put back, so the .mjs hooks keep running. Only after all of it succeeded
// does it remove the TypeScript checkout and wrappers (internal/handoff/tscheckout); a failure
// there leaves the take-over done and lists the commands that finish the job.
//
// A second run finds nothing to take over and changes nothing.
package upgrade

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/elvisgastelum/agent-config/internal/app"
	"github.com/elvisgastelum/agent-config/internal/catalog"
	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/handoff/tscheckout"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/textedit"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Step names a stage of Execute, in run order.
type Step string

const (
	// StepFormat writes the formats TypeScript 0.26 converts only in memory in the current
	// format, and forgets records whose project folder is gone.
	StepFormat Step = "format"
	// StepHooks swaps every node hook entry (and the statusLine command) for its agi entry.
	StepHooks Step = "hooks"
	// StepScripts removes the installed .mjs hooks and statusline.sh.
	StepScripts Step = "scripts"
	// StepReapply re-applies every scope in the manifest and stamps the records as taken over.
	StepReapply Step = "reapply"
	// StepCheckout removes the TypeScript checkout and wrappers. It runs only after every
	// other step succeeded and is never rolled back.
	StepCheckout Step = "checkout"
)

// Options are the seams Execute and NewPlan use; the zero value is the real system.
type Options struct {
	// GitStatus returns `git status --porcelain` for dir; nil runs git.
	GitStatus func(dir string) (string, error)
	// Now stamps the backup directory; nil means time.Now.
	Now func() time.Time
	// AfterStep runs after each step of Execute before the checkout step; an error fails the
	// run there, which rolls everything back. Tests use it to force a failure.
	AfterStep func(Step) error
}

func (o Options) gitStatus(dir string) (string, error) {
	if o.GitStatus != nil {
		return o.GitStatus(dir)
	}
	out, err := exec.Command("git", "-C", dir, "status", "--porcelain").Output()
	return string(out), err
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// Plan is what the take-over would do. Build it with NewPlan.
type Plan struct {
	// Install is what detect found. When it found nothing, the plan is empty.
	Install detect.TSInstall
	// Format lists the format rewrites, one line each.
	Format []string
	// Forget lists the projects whose folder is gone: their records and catalog entries are
	// forgotten.
	Forget []string
	// Changes are the ops the re-apply would create, update or remove: the hook swap, the
	// script removals and every other change of a full re-apply.
	Changes []ops.Planned
	// Kept are files the user changed since install: the take-over leaves them as they are.
	Kept []string
	// Checkout is the removal of the TypeScript checkout and wrappers, nil when there is none
	// or when it was refused (CheckoutErr).
	Checkout *tscheckout.Plan
	// CheckoutErr says why the checkout cannot be removed; the take-over still runs and the
	// checkout is left for the user.
	CheckoutErr error
	// CustomCheckout is set when the checkout is not agi's data directory: the whole git
	// working tree at CheckoutPath goes. The caller must name it when asking to confirm.
	CustomCheckout bool
	// CheckoutPath is the TypeScript checkout, "" when there is none.
	CheckoutPath string

	app *app.App
	cfg config.Config
}

// Empty reports whether there is nothing to take over.
func (p *Plan) Empty() bool { return p == nil || !p.Install.Found() }

// Confirmation is the question to ask before Execute, naming the checkout when the whole
// git working tree outside agi's data directory is about to be removed.
func (p *Plan) Confirmation() string {
	if p.CustomCheckout && p.Checkout != nil {
		return fmt.Sprintf("Take over the TypeScript install and delete the git working tree %s?", p.app.Tildify(p.CheckoutPath))
	}
	return "Take over the TypeScript install?"
}

// Lines is the dry-run listing: the format rewrites, the forgotten projects, the re-apply
// changes, then the checkout and wrapper removal.
func (p *Plan) Lines() []string {
	if p.Empty() {
		return nil
	}
	tildify := p.app.Tildify
	var out []string
	for _, f := range p.Format {
		out = append(out, "rewrite "+f)
	}
	for _, f := range p.Forget {
		out = append(out, "forget  "+tildify(f)+" (folder is gone)")
	}
	for _, c := range p.Changes {
		out = append(out, fmt.Sprintf("%-7s %s %s", string(c.Action), c.Op.Label, tildify(c.Op.Path)))
	}
	for _, k := range p.Kept {
		out = append(out, "keep    "+tildify(k)+" (you changed it since install; left as it is)")
	}
	switch {
	case p.CheckoutErr != nil:
		out = append(out, "leave   "+tildify(p.CheckoutPath)+" ("+p.CheckoutErr.Error()+")")
	case p.Checkout != nil:
		if p.CustomCheckout {
			out = append(out, "delete  the whole git working tree "+tildify(p.CheckoutPath)+" (not agi's data directory)")
		}
		for _, l := range p.Checkout.Lines(tildify) {
			verb, path, _ := strings.Cut(l, " ")
			out = append(out, fmt.Sprintf("%-7s %s", verb, path))
		}
	}
	return out
}

// NewPlan reads the install and plans the take-over. It changes nothing.
func NewPlan(a *app.App, o Options) (*Plan, error) {
	p := a.Paths()
	plan := &Plan{app: a, Install: detect.FindTSInstall(p)}
	if !plan.Install.Found() {
		return plan, nil
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		return nil, err
	}
	plan.cfg = cfg
	m, err := manifest.Load(p.StatePaths().Manifest)
	if err != nil {
		return nil, err
	}
	if plan.Format, err = formatLines(a, m); err != nil {
		return nil, err
	}
	plan.Forget = goneProjects(cfg, m)
	full, err := a.BuildPlan(withoutProjects(cfg, plan.Forget), nil)
	if err != nil {
		return nil, err
	}
	edited, err := userEdited(a)
	if err != nil {
		return nil, err
	}
	for _, c := range full.Changes() {
		if edited(c) {
			plan.Kept = append(plan.Kept, c.Op.Path)
		} else {
			plan.Changes = append(plan.Changes, c)
		}
	}
	plan.CheckoutPath = plan.Install.Checkout
	plan.Checkout, plan.CustomCheckout, plan.CheckoutErr = planCheckout(a, plan.Install, o)
	return plan, nil
}

// planCheckout plans the checkout removal. A checkout outside agi's data directory goes
// whole, so it is refused while its git working tree has changes.
func planCheckout(a *app.App, t detect.TSInstall, o Options) (*tscheckout.Plan, bool, error) {
	if t.Checkout == "" && len(t.Wrappers) == 0 {
		return nil, false, nil
	}
	pl, err := tscheckout.NewPlan(a.Paths(), t)
	if err != nil {
		return nil, false, err
	}
	custom := slices.ContainsFunc(pl.Items, func(it tscheckout.Item) bool { return it.Kind == tscheckout.Checkout })
	if t.Checkout == "" || pl.Empty() {
		return pl, custom, nil
	}
	status, err := o.gitStatus(t.Checkout)
	switch {
	case err != nil && custom:
		return nil, true, fmt.Errorf("cannot tell whether its git working tree has changes (%v); remove it yourself", err)
	case err != nil:
		// agi's data directory is an install, not a working copy: install.sh cloned it and
		// nothing else writes there, so a git that cannot run does not hold the removal back.
	case dirtyOutside(t.Checkout, status, pl.Kept):
		return nil, custom, errors.New("its git working tree has uncommitted changes; commit or discard them and run agi finish-upgrade again")
	}
	return pl, custom, nil
}

// dirtyOutside reports whether `git status --porcelain` output for checkout names a path that
// is not inside one of the kept Go paths (the hook shim directory shows as untracked once the
// take-over writes it).
func dirtyOutside(checkout, porcelain string, kept []string) bool {
	for _, line := range strings.Split(porcelain, "\n") {
		if len(strings.TrimSpace(line)) == 0 {
			continue
		}
		if len(line) < 4 {
			return true
		}
		rel := line[3:]
		if _, to, ok := strings.Cut(rel, " -> "); ok {
			rel = to
		}
		if unq, err := strconv.Unquote(rel); err == nil {
			rel = unq
		}
		path := filepath.Join(checkout, filepath.FromSlash(strings.TrimSuffix(rel, "/")))
		if !slices.ContainsFunc(kept, func(k string) bool {
			return path == k || strings.HasPrefix(path, k+string(filepath.Separator))
		}) {
			return true
		}
	}
	return false
}

// Result is what Execute did.
type Result struct {
	// BackupDir holds the manifest and configuration as they were before the run; "" when
	// nothing was taken over.
	BackupDir string
	// Formatted are the format rewrites made.
	Formatted []string
	// Forgot are the projects whose records and catalog entries were forgotten.
	Forgot []string
	// Applied are the ops the take-over applied, every step together.
	Applied []ops.Planned
	// Projects are the repositories whose files the take-over changed, sorted.
	Projects []string
	// Kept are files the user changed since they were installed; the take-over left them as
	// they are instead of updating them, and an uninstall keeps them.
	Kept []string
	// Notes are the ops engine notes, such as files left as the user changed them.
	Notes []string
	// RolledBack is set when a step failed and everything was put back; Err says why.
	RolledBack bool
	// Err is why the take-over failed, nil on success.
	Err error
	// RestoreErr is set when putting things back after a failure failed too; BackupDir still
	// holds the manifest and configuration from before the run.
	RestoreErr error
	// Checkout is what the checkout removal did; it ran only when everything else succeeded.
	Checkout tscheckout.Result
	// CheckoutRan reports whether the checkout step ran.
	CheckoutRan bool
	// CheckoutErr says why the checkout and wrappers were left (refused or changed since the
	// plan).
	CheckoutErr error
}

// OK reports whether the take-over and the checkout removal both succeeded.
func (r Result) OK() bool {
	return r.Err == nil && r.CheckoutErr == nil && r.Checkout.OK()
}

// Execute runs a plan built by NewPlan; the caller has confirmed it. An empty plan does
// nothing. Execute re-reads the install, so a plan that went stale is taken over as it is
// now, except that a checkout removal different from the confirmed one is refused.
func Execute(plan *Plan, o Options) Result {
	var res Result
	if plan.Empty() {
		return res
	}
	a := plan.app
	if plan.recordsDone() {
		// Only the checkout or wrappers are left (an earlier run left them): no snapshot, no
		// backup, no rewrite, straight to the last step.
		return removeCheckout(plan, o, res)
	}
	st := a.Paths().StatePaths()

	snap, err := newSnapshot(st.Backups)
	if err != nil {
		res.Err = err
		return res
	}
	if err := snapshotTargets(a, snap); err != nil {
		res.Err = fmt.Errorf("could not read the install before changing it: %w", err)
		return res
	}
	if res.BackupDir, err = backupState(a, o.now()); err != nil {
		res.Err = fmt.Errorf("could not back up the manifest: %w", err)
		return res
	}

	if err := takeOver(a, o, plan.Forget, &res); err != nil {
		res.Err = err
		res.RolledBack = true
		res.Applied, res.Projects, res.Formatted, res.Forgot, res.Kept, res.Notes = nil, nil, nil, nil, nil, nil
		res.RestoreErr = snap.restore()
		return res
	}

	return removeCheckout(plan, o, res)
}

// recordsDone reports whether the records and hooks are already taken over: nothing to
// rewrite, forget or change, and no TypeScript record or node hook. Files kept as the user
// changed them do not count: the take-over never writes them.
func (p *Plan) recordsDone() bool {
	return p.Install.TSRecords == 0 && p.Install.NodeHooks == 0 &&
		len(p.Format) == 0 && len(p.Forget) == 0 && len(p.Changes) == 0
}

// removeCheckout is the last step: the TypeScript checkout and wrappers, planned again on
// what is on disk now and run only when that plan is the confirmed one.
func removeCheckout(plan *Plan, o Options, res Result) Result {
	a := plan.app
	t := detect.FindTSInstall(a.Paths())
	if t.Checkout == "" && len(t.Wrappers) == 0 {
		return res
	}
	pl, _, err := planCheckout(a, t, o)
	switch {
	case err != nil:
		res.CheckoutErr = err
	case !sameRemoval(plan.Checkout, pl):
		res.CheckoutErr = errors.New("the TypeScript checkout or wrappers changed since the plan; run agi finish-upgrade again")
	default:
		res.CheckoutRan = true
		res.Checkout = pl.Execute()
	}
	return res
}

// takeOver runs every step before the checkout one. Any error means the caller rolls back.
func takeOver(a *app.App, o Options, forget []string, res *Result) error {
	after := func(s Step) error {
		if o.AfterStep != nil {
			return o.AfterStep(s)
		}
		return nil
	}
	projects := map[string]bool{}

	// Format rewrite and forgotten projects.
	cfg, err := rewriteFormats(a, forget, res)
	if err != nil {
		return fmt.Errorf("rewrite the install in the current format: %w", err)
	}
	if err := after(StepFormat); err != nil {
		return err
	}

	// Hook swap, then the scripts nothing runs any more, then everything else.
	for _, s := range []struct {
		step Step
		keep func(ops.Planned) bool
	}{
		{StepHooks, isHookChange},
		{StepScripts, isScriptRemoval},
		{StepReapply, func(ops.Planned) bool { return true }},
	} {
		before, err := manifest.Load(a.Paths().StatePaths().Manifest)
		if err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
		if err := applyStep(a, cfg, s.step, s.keep, res, projects); err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
		switch s.step {
		case StepHooks:
			err = keepSwapPositions(a.Paths().StatePaths().Manifest, before.Records)
		case StepScripts:
			err = inheritCreatedDirs(a.Paths().StatePaths().Manifest, before.Records)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", s.step, err)
		}
		if s.step == StepReapply {
			if err := stampTakenOver(a); err != nil {
				return fmt.Errorf("%s: %w", s.step, err)
			}
			if left := detect.FindTSInstall(a.Paths()); left.TSRecords > 0 || left.NodeHooks > 0 {
				return fmt.Errorf("%s: still TypeScript after the re-apply (%s)", s.step, left.Summary(a.Tildify))
			}
		}
		if err := after(s.step); err != nil {
			return err
		}
	}
	for pr := range projects {
		res.Projects = append(res.Projects, pr)
	}
	slices.Sort(res.Projects)
	return nil
}

// applyStep plans a full re-apply and applies the ops keep selects, in plan order. The script
// removals go in reverse, as an uninstall would: the first script installed records the
// directories it created, so it goes last and they can be pruned.
func applyStep(a *app.App, cfg config.Config, step Step, keep func(ops.Planned) bool, res *Result, projects map[string]bool) error {
	full, err := a.BuildPlan(cfg, nil)
	if err != nil {
		return err
	}
	edited, err := userEdited(a)
	if err != nil {
		return err
	}
	var sel []ops.Planned
	for _, pl := range full.Ops {
		if !keep(pl) {
			continue
		}
		if edited(pl) {
			if !slices.Contains(res.Kept, pl.Op.Path) {
				res.Kept = append(res.Kept, pl.Op.Path)
			}
			continue
		}
		sel = append(sel, pl)
	}
	if step == StepScripts {
		slices.Reverse(sel)
	}
	applied, err := a.Apply(cfg, app.Plan{Ops: sel})
	if err != nil {
		return err
	}
	res.Notes = append(res.Notes, applied.Notes...)
	if len(applied.Errors) > 0 {
		var msgs []string
		for _, e := range applied.Errors {
			msgs = append(msgs, fmt.Sprintf("%s (%s): %s", e.Op.Label, a.Tildify(e.Op.Path), e.Err))
		}
		return errors.New(strings.Join(msgs, "; "))
	}
	for _, pl := range applied.Changes() {
		res.Applied = append(res.Applied, pl)
		if project := projectOf(pl.Op.Item); project != "" {
			projects[project] = true
		}
	}
	return nil
}

// userEdited returns a test for an update that would overwrite a file the user changed since
// it was installed. A re-apply backs their copy up and overwrites it; the take-over leaves it
// as they have it, so its record keeps the installed sha and an uninstall still keeps it.
func userEdited(a *app.App) (func(ops.Planned) bool, error) {
	m, err := manifest.Load(a.Paths().StatePaths().Manifest)
	if err != nil {
		return nil, err
	}
	records := map[string]*manifest.Record{}
	for _, r := range m.Records {
		records[manifest.RecordKey(r)] = r
	}
	return func(pl ops.Planned) bool {
		if pl.Action != ops.ActionUpdate || pl.Op.Kind != manifest.KindFile {
			return false
		}
		r := records[manifest.OpKey(pl.Op)]
		if r == nil || r.Sha == nil || *r.Sha == "" {
			return false
		}
		data, err := os.ReadFile(pl.Op.Path)
		return err == nil && ops.Sha256(string(data)) != *r.Sha
	}, nil
}

// inheritCreatedDirs hands the directories a removed script record created, and that are
// still there, to a remaining record inside them, so that an uninstall still removes them once
// empty: statusline.sh records ~/.claude when it created it. The heir is the first record inside
// the directory of the same item and runtime, else the first record inside it.
func inheritCreatedDirs(file string, before []*manifest.Record) error {
	m, err := manifest.Load(file)
	if err != nil {
		return err
	}
	now := map[string]bool{}
	for _, r := range m.Records {
		now[manifest.RecordKey(r)] = true
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	changed := false
	for _, gone := range before {
		if now[manifest.RecordKey(gone)] {
			continue
		}
		for _, dir := range gone.CreatedDirs {
			if _, err := os.Stat(dir); err != nil {
				continue
			}
			inside := func(r *manifest.Record) bool {
				return strings.HasPrefix(r.Path, dir+string(filepath.Separator))
			}
			i := slices.IndexFunc(m.Records, func(r *manifest.Record) bool {
				return inside(r) && str(r.Item) == str(gone.Item) && r.Runtime == gone.Runtime
			})
			if i < 0 {
				i = slices.IndexFunc(m.Records, inside)
			}
			if i < 0 || slices.Contains(m.Records[i].CreatedDirs, dir) {
				continue
			}
			m.Records[i].CreatedDirs = append(m.Records[i].CreatedDirs, dir)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return manifest.Save(file, m)
}

// keepSwapPositions moves each hook record the swap wrote to the place of the record it
// replaced. The swap appends it, but an uninstall undoes records in reverse order, so a record
// that created the settings file must stay before the other records of that file for the
// uninstall to remove the file it created. A new record pairs with the first gone hook record
// of the same file, event, item, runtime and component, as ops pairs a swap.
func keepSwapPositions(file string, before []*manifest.Record) error {
	m, err := manifest.Load(file)
	if err != nil {
		return err
	}
	now := map[string]bool{}
	for _, r := range m.Records {
		now[manifest.RecordKey(r)] = true
	}
	pos := map[string]int{}
	for i, r := range before {
		pos[manifest.RecordKey(r)] = i
	}
	used := map[int]bool{}
	rank := make(map[*manifest.Record]int, len(m.Records))
	moved := false
	for _, r := range m.Records {
		key := manifest.RecordKey(r)
		if i, ok := pos[key]; ok {
			rank[r] = 2 * i
			continue
		}
		rank[r] = 2 * len(before)
		if r.Kind != manifest.KindJSONHook {
			continue
		}
		for i, old := range before {
			if used[i] || now[manifest.RecordKey(old)] || !sameHookSlot(old, r) {
				continue
			}
			used[i] = true
			// Just after the place of the record it replaced, which is gone.
			rank[r] = 2*i + 1
			moved = true
			break
		}
	}
	if !moved {
		return nil
	}
	slices.SortStableFunc(m.Records, func(x, y *manifest.Record) int { return rank[x] - rank[y] })
	return manifest.Save(file, m)
}

// sameHookSlot reports whether two json-hook records are the same hook of the same item.
func sameHookSlot(a, b *manifest.Record) bool {
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return a.Kind == manifest.KindJSONHook && b.Kind == manifest.KindJSONHook &&
		a.Path == b.Path && a.Runtime == b.Runtime && a.Component == b.Component &&
		str(a.Item) == str(b.Item) && str(a.Event) == str(b.Event)
}

// isHookChange selects the hook shim, every json-hook change and the statusLine command.
func isHookChange(pl ops.Planned) bool {
	if pl.Op.Item == hookcmd.ShimItem || pl.Op.Kind == manifest.KindJSONHook {
		return true
	}
	if pl.Record != nil && pl.Record.Kind == manifest.KindJSONHook {
		return true
	}
	pointer := pl.Op.Pointer
	if pl.Record != nil && pl.Record.Pointer != nil {
		pointer = pl.Record.Pointer
	}
	return pl.Op.Kind == manifest.KindJSONSet && len(pointer) > 0 && pointer[0] == "statusLine"
}

// isScriptRemoval selects the removal of an installed .mjs hook or statusline.sh.
func isScriptRemoval(pl ops.Planned) bool {
	r := pl.Record
	if pl.Action != ops.ActionRemove || r == nil || r.Kind != manifest.KindFile {
		return false
	}
	return strings.HasSuffix(r.Path, ".mjs") || filepath.Base(r.Path) == "statusline.sh"
}

// stampTakenOver gives every TypeScript-era record this version: agi now owns it, and the
// re-apply proved its content is what this version writes, or the user's.
func stampTakenOver(a *app.App) error {
	file := a.Paths().StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		return err
	}
	changed := false
	v := a.Version()
	for _, r := range m.Records {
		if r.Version != nil && version.IsTSEra(*r.Version) {
			r.Version = &v
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return manifest.Save(file, m)
}

// snapshotTargets records every path the take-over may write: the manifest, the
// configuration, every recorded path and every path the re-apply plans.
func snapshotTargets(a *app.App, snap *snapshot) error {
	p := a.Paths()
	targets := []string{p.StatePaths().Manifest, p.ConfigPath()}
	m, err := manifest.Load(p.StatePaths().Manifest)
	if err != nil {
		return err
	}
	for _, r := range m.Records {
		targets = append(targets, r.Path)
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		return err
	}
	full, err := a.BuildPlan(cfg, nil)
	if err != nil {
		return err
	}
	for _, pl := range full.Ops {
		targets = append(targets, pl.Op.Path)
	}
	targets = append(targets, hookcmd.ShimPath(p))
	for _, t := range targets {
		if err := snap.add(t); err != nil {
			return err
		}
	}
	return nil
}

// backupState copies the manifest and the configuration into a new directory under the state
// directory and returns it. They are kept after a successful run.
func backupState(a *app.App, now time.Time) (string, error) {
	p := a.Paths()
	dir := filepath.Join(p.StatePaths().Dir, "finish-upgrade", now.UTC().Format("2006-01-02T15-04-05.000Z"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for _, f := range []string{p.StatePaths().Manifest, p.ConfigPath()} {
		data, err := os.ReadFile(f)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(f)), data, 0o600); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// sameRemoval reports whether two checkout plans remove the same paths.
func sameRemoval(a, b *tscheckout.Plan) bool {
	paths := func(p *tscheckout.Plan) []string {
		if p == nil {
			return nil
		}
		var out []string
		for _, it := range p.Items {
			out = append(out, it.Path)
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(paths(a), paths(b))
}

// goneProjects lists the projects named by catalog entries or records whose folder is gone,
// sorted. A folder that cannot be checked for another reason is kept.
func goneProjects(cfg config.Config, m *manifest.Manifest) []string {
	seen := map[string]bool{}
	var out []string
	check := func(project string) {
		if project == "" || seen[project] {
			return
		}
		seen[project] = true
		if _, err := os.Stat(project); errors.Is(err, os.ErrNotExist) {
			out = append(out, project)
		}
	}
	for _, e := range cfg.Catalog {
		check(e.Project)
	}
	for _, r := range m.Records {
		if r.Item != nil {
			check(projectOf(*r.Item))
		}
	}
	slices.Sort(out)
	return out
}

// projectOf is the project folder of a catalog entry key such as "kaneo@/repo", "" for a
// user-scope key or a key that is not a catalog entry (the hook shim).
func projectOf(key string) string {
	if !strings.Contains(key, "@") {
		return ""
	}
	_, project := catalog.ParseEntryKey(key)
	if !filepath.IsAbs(project) {
		return ""
	}
	return project
}

// withoutProjects is cfg without the catalog entries of the projects.
func withoutProjects(cfg config.Config, projects []string) config.Config {
	if len(projects) == 0 {
		return cfg
	}
	out := cfg
	out.Catalog = slices.DeleteFunc(slices.Clone(cfg.Catalog), func(e config.Entry) bool {
		return e.Project != "" && slices.Contains(projects, e.Project)
	})
	return out
}

// legacyBlock reports whether a block record's file still holds the pre-rename markers in
// place of agent-config's own.
func legacyBlock(r *manifest.Record) (string, bool) {
	if r.Kind != manifest.KindBlock || len(r.Markers) > 0 {
		return "", false
	}
	data, err := os.ReadFile(r.Path)
	if err != nil {
		return "", false
	}
	text := string(data)
	own := textedit.Markers{{textedit.BlockBegin, textedit.BlockEnd}}
	old := textedit.Markers{{textedit.LegacyBlockBegin, textedit.LegacyBlockEnd}}
	if textedit.HasBlock(text, own) || !textedit.HasBlock(text, old) {
		return "", false
	}
	return text, true
}

// legacyBackup is the current location of a backup recorded under the pre-rename state
// directory, when the file is there.
func legacyBackup(a *app.App, r *manifest.Record) (string, bool) {
	if r.Backup == nil || *r.Backup == "" {
		return "", false
	}
	to := manifest.ResolveBackup(a.Paths(), *r.Backup)
	if to == *r.Backup {
		return "", false
	}
	if _, err := os.Stat(to); err != nil {
		return "", false
	}
	return to, true
}

// rawFacts reads what loading hides: whether the configuration has the pre-0.5 runtimes
// list, and how many manifest records have no item.
func rawFacts(a *app.App) (runtimesList bool, itemless int) {
	p := a.Paths()
	if data, err := os.ReadFile(p.ConfigPath()); err == nil {
		if root, errs := jsonc.Parse(string(data), nil); len(errs) == 0 && root != nil && root.Kind == jsonc.Object {
			if v, ok := root.Get("runtimes"); ok && v.Kind == jsonc.Array {
				runtimesList = true
			}
		}
	}
	if data, err := os.ReadFile(p.StatePaths().Manifest); err == nil {
		if root, errs := jsonc.Parse(string(data), nil); len(errs) == 0 && root != nil && root.Kind == jsonc.Object {
			if list, ok := root.Get("records"); ok && list.Kind == jsonc.Array {
				for _, el := range list.Items {
					if el.Kind != jsonc.Object {
						continue
					}
					_, hasItem := el.Get("item")
					c, ok := el.Get("component")
					if !hasItem && !(ok && c.Kind == jsonc.String && c.Str == "catalog") {
						itemless++
					}
				}
			}
		}
	}
	return runtimesList, itemless
}

// formatLines lists the format rewrites rewriteFormats would make.
func formatLines(a *app.App, m *manifest.Manifest) ([]string, error) {
	var out []string
	runtimesList, itemless := rawFacts(a)
	if runtimesList {
		out = append(out, "the configuration's runtimes list as the model-ladder catalog entry "+a.Tildify(a.Paths().ConfigPath()))
	}
	if itemless > 0 {
		out = append(out, fmt.Sprintf("%d manifest record(s) without an item as model-ladder@user", itemless))
	}
	for _, r := range m.Records {
		if _, ok := legacyBlock(r); ok {
			out = append(out, "the model-ladder block markers as agent-config ones "+a.Tildify(r.Path))
		}
		if to, ok := legacyBackup(a, r); ok {
			out = append(out, "the backup path of "+a.Tildify(r.Path)+" as "+a.Tildify(to))
		}
	}
	return out, nil
}

// rewriteFormats writes the formats TypeScript 0.26 converts only in memory in the current
// format: the configuration's runtimes list, records without an item, the pre-rename block
// markers and the pre-rename backup paths. It also forgets the records and catalog entries
// of projects whose folder is gone. It returns the configuration to re-apply.
func rewriteFormats(a *app.App, forget []string, res *Result) (config.Config, error) {
	p := a.Paths()
	file := p.StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		return config.Config{}, err
	}
	cfg, err := a.LoadConfig()
	if err != nil {
		return config.Config{}, err
	}
	if res.Formatted, err = formatLines(a, m); err != nil {
		return config.Config{}, err
	}
	// Only what the user saw in the plan and is still gone: a folder that went away since
	// (an unmounted volume) is not forgotten unasked.
	for _, project := range goneProjects(cfg, m) {
		if slices.Contains(forget, project) {
			res.Forgot = append(res.Forgot, project)
		}
	}
	for _, r := range m.Records {
		if text, ok := legacyBlock(r); ok {
			next := strings.Replace(text, textedit.LegacyBlockBegin, textedit.BlockBegin, 1)
			begin := strings.Index(next, textedit.BlockBegin)
			if end := strings.Index(next[begin:], textedit.LegacyBlockEnd); end >= 0 {
				end += begin
				next = next[:end] + textedit.BlockEnd + next[end+len(textedit.LegacyBlockEnd):]
			}
			if err := writeKeepMode(r.Path, next); err != nil {
				return config.Config{}, err
			}
		}
		if to, ok := legacyBackup(a, r); ok {
			r.Backup = &to
		}
	}
	m.Records = slices.DeleteFunc(m.Records, func(r *manifest.Record) bool {
		if r.Item == nil {
			return false
		}
		project := projectOf(*r.Item)
		return project != "" && slices.Contains(res.Forgot, project)
	})
	// Saving writes every record with its item, and the configuration without the runtimes list.
	if err := manifest.Save(file, m); err != nil {
		return config.Config{}, err
	}
	cfg = withoutProjects(cfg, res.Forgot)
	if err := a.SaveConfig(cfg); err != nil {
		return config.Config{}, err
	}
	return cfg, nil
}

// writeKeepMode replaces path's content through a sibling temporary file, keeping its mode and
// writing through a symlink to the file it points to.
func writeKeepMode(path, content string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(real)
	if err != nil {
		return err
	}
	tmp := real + ".agent-config-tmp"
	if err := os.WriteFile(tmp, []byte(content), info.Mode().Perm()); err != nil {
		return err
	}
	if err := os.Chmod(tmp, info.Mode().Perm()); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, real); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
