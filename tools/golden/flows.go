package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Golden groups, in recording order.
const (
	groupBase    = "base"
	groupSeeded  = "seeded"
	groupCLI     = "cli"
	groupHandoff = "handoff"
)

// Groups returns the group names in recording order.
func Groups() []string {
	return []string{groupBase, groupSeeded, groupCLI, groupHandoff}
}

// parseGroup maps the --group value to the groups to record.
func parseGroup(g string) ([]string, error) {
	if g == "" || g == "all" {
		return Groups(), nil
	}
	if !slices.Contains(Groups(), g) {
		return nil, fmt.Errorf("%w: unknown group %q (want all, %s)", errUsage, g, strings.Join(Groups(), ", "))
	}
	return []string{g}, nil
}

// Flow is one free-form recorded case: a seed, then steps that may edit files first.
type Flow struct {
	Group, Name string
	Seed        []SeedEntry
	Steps       []FlowStep
}

// SeedEntry is one file, directory or symlink written before the first step.
type SeedEntry struct {
	Path    string // "HOME/rel" or "PROJECT/rel"
	Content string
	Link    string // non-empty: a symlink with this target (may use placeholders)
	Exec    bool
	Dir     bool
}

// FlowStep is one recorded step. Args nil means no command (a seed or edit-only step).
type FlowStep struct {
	Name       string // "NN-slug"
	Args       []string
	Tree       bool
	Edits      []FlowEdit // applied before the command
	Idempotent bool       // stdout must be a --json plan of only unchanged or skip actions
}

// FlowEdit writes (or appends to) a sandbox file before a step's command.
type FlowEdit struct {
	Path    string // "HOME/rel" or "PROJECT/rel"
	Content string
	Append  bool
}

// expandPlaceholders replaces {home} and {project} with the sandbox paths.
func (sb *sandbox) expandPlaceholders(s string) string {
	return strings.NewReplacer("{home}", sb.home, "{project}", sb.project).Replace(s)
}

func (sb *sandbox) expandArgs(args []string) []string {
	if args == nil {
		return nil
	}
	out := make([]string, len(args))
	for i, a := range args {
		out[i] = sb.expandPlaceholders(a)
	}
	return out
}

// writeFlowSeed applies seed entries in slice order.
func writeFlowSeed(sb *sandbox, seed []SeedEntry) error {
	for _, e := range seed {
		p, err := sb.seedPath(e.Path)
		if err != nil {
			return err
		}
		switch {
		case e.Link != "":
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.Symlink(sb.expandPlaceholders(e.Link), p); err != nil {
				return err
			}
		case e.Dir:
			if err := os.MkdirAll(p, 0o755); err != nil {
				return err
			}
		default:
			mode := os.FileMode(0o644)
			if e.Exec {
				mode = 0o755
			}
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(p, []byte(e.Content), mode); err != nil {
				return err
			}
			if err := os.Chmod(p, mode); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyEdits runs a step's edits; an append to a missing file fails the record.
func applyEdits(sb *sandbox, edits []FlowEdit) error {
	for _, e := range edits {
		p, err := sb.seedPath(e.Path)
		if err != nil {
			return err
		}
		if e.Append {
			f, err := os.OpenFile(p, os.O_WRONLY|os.O_APPEND, 0)
			if err != nil {
				return fmt.Errorf("append to %s: %w", e.Path, err)
			}
			_, werr := f.WriteString(e.Content)
			if cerr := f.Close(); werr == nil {
				werr = cerr
			}
			if werr != nil {
				return werr
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(e.Content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

func (r *recorder) recordFlow(f Flow) error {
	sb, err := r.newSandbox()
	if err != nil {
		return err
	}
	defer sb.close()
	norm := NewNormalizer(sb.root, r.tsDir, r.nodeBin, r.tsVersion, r.nodeVersion)
	if err := writeFlowSeed(sb, f.Seed); err != nil {
		return err
	}
	dir := filepath.Join(r.out, f.Name)
	step := func(name string, args []string, tree bool) (cliResult, error) {
		var res cliResult
		if args != nil {
			if res, err = r.run(sb, args); err != nil {
				return res, fmt.Errorf("%s: %w", name, err)
			}
		}
		return res, r.writeStep(filepath.Join(dir, name), sb, norm, args, res, tree)
	}
	if len(f.Seed) > 0 {
		if _, err := step("00-seed", nil, true); err != nil {
			return err
		}
	}
	// After 00-seed, so its LearnStamps has run and a seeded backup stamp reads <STAMP>.
	if err := writeFlowJSON(dir, f, norm); err != nil {
		return err
	}
	for _, st := range f.Steps {
		if err := applyEdits(sb, st.Edits); err != nil {
			return fmt.Errorf("%s: %w", st.Name, err)
		}
		res, err := step(st.Name, sb.expandArgs(st.Args), st.Tree)
		if err != nil {
			return err
		}
		if err := writeEdits(filepath.Join(dir, st.Name), st.Edits, norm); err != nil {
			return fmt.Errorf("%s: %w", st.Name, err)
		}
		if st.Idempotent {
			if err := checkReapply(res.stdout); err != nil {
				return fmt.Errorf("%s: %w", st.Name, err)
			}
		}
	}
	return nil
}

// writeEdits records the edits a step applied, in order, as edits.json.
func writeEdits(stepDir string, edits []FlowEdit, norm *Normalizer) error {
	if len(edits) == 0 {
		return nil
	}
	type editJSON struct {
		Path    string `json:"path"`
		Content string `json:"content"`
		Append  bool   `json:"append"`
	}
	list := make([]editJSON, 0, len(edits))
	for _, e := range edits {
		list = append(list, editJSON{norm.Text(e.Path), norm.Text(e.Content), e.Append})
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(stepDir, "edits.json"), append(data, '\n'), 0o644)
}

// writeFlowJSON writes scenario.json: name, group, the sorted normalised seed paths (as base
// does) and the step names.
func writeFlowJSON(dir string, f Flow, norm *Normalizer) error {
	seed := make([]string, 0, len(f.Seed))
	for _, e := range f.Seed {
		seed = append(seed, norm.Text(e.Path))
	}
	slices.Sort(seed)
	steps := []string{}
	if len(f.Seed) > 0 {
		steps = append(steps, "00-seed")
	}
	for _, st := range f.Steps {
		steps = append(steps, st.Name)
	}
	data, err := json.MarshalIndent(struct {
		Name  string   `json:"name"`
		Group string   `json:"group"`
		Seed  []string `json:"seed"`
		Steps []string `json:"steps"`
	}{f.Name, f.Group, seed, steps}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "scenario.json"), append(data, '\n'), 0o644)
}

// Flows returns every flow of the seeded, cli and handoff groups in recording order.
func Flows() []Flow {
	var out []Flow
	out = append(out, seededFlows()...)
	out = append(out, cliFlows()...)
	out = append(out, handoffFlows()...)
	return out
}

// FlowsIn returns the flows of one group.
func FlowsIn(group string) []Flow {
	var out []Flow
	for _, f := range Flows() {
		if f.Group == group {
			out = append(out, f)
		}
	}
	return out
}

// ListCases returns "<group>/<name>" for every case in recording order.
func ListCases() []string {
	var out []string
	for _, s := range Scenarios() {
		out = append(out, groupBase+"/"+s.Name)
	}
	for _, f := range Flows() {
		out = append(out, f.Group+"/"+f.Name)
	}
	return out
}

const kaneoURL = "https://kaneo.example.com"

// flowBuilder numbers steps NN-slug and builds install/uninstall argv for one scope.
type flowBuilder struct {
	f Flow
	// scope is "--project {project}" or empty; runtimes is the repeated "--runtime R" text.
	scope, runtimes string
}

func newFlow(group, name string) *flowBuilder {
	return &flowBuilder{f: Flow{Group: group, Name: name}}
}

func runtimeFlags(rts ...string) string {
	var parts []string
	for _, r := range rts {
		parts = append(parts, "--runtime "+r)
	}
	return strings.Join(parts, " ")
}

func (b *flowBuilder) seed(e ...SeedEntry) *flowBuilder {
	b.f.Seed = append(b.f.Seed, e...)
	return b
}

func (b *flowBuilder) project() *flowBuilder {
	b.scope = "--project {project}"
	return b
}

func (b *flowBuilder) rt(rts ...string) *flowBuilder {
	b.runtimes = runtimeFlags(rts...)
	return b
}

func (b *flowBuilder) add(slug string, tree, idem bool, cmd string, edits ...FlowEdit) *flowBuilder {
	st := FlowStep{
		Name:       fmt.Sprintf("%02d-%s", len(b.f.Steps)+1, slug),
		Tree:       tree,
		Edits:      edits,
		Idempotent: idem,
	}
	if cmd != "" {
		st.Args = flags(cmd)
	}
	b.f.Steps = append(b.f.Steps, st)
	return b
}

func (b *flowBuilder) installCmd(item, extra string) string {
	return strings.Join(nonEmpty("install", item, b.scope, b.runtimes, extra, "--yes"), " ")
}

func (b *flowBuilder) uninstallCmd(item, extra string) string {
	return strings.Join(nonEmpty("uninstall", item, b.scope, extra, "--yes"), " ")
}

func nonEmpty(parts ...string) []string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// install adds an install step; extra holds the item's settings flags.
func (b *flowBuilder) install(item, extra string) *flowBuilder {
	return b.add("install-"+item, true, false, b.installCmd(item, extra))
}

// reapply re-runs the same install with --json and requires only unchanged or skip actions.
func (b *flowBuilder) reapply(item, extra string) *flowBuilder {
	return b.add("reapply-"+item, true, true, b.installCmd(item, extra)+" --json")
}

// quiet turns off the tree of the steps added so far (they keep cmd, stdout, stderr and exit code).
func (b *flowBuilder) quiet() *flowBuilder {
	for i := range b.f.Steps {
		b.f.Steps[i].Tree = false
	}
	return b
}

func (b *flowBuilder) uninstall(item string) *flowBuilder {
	return b.add("uninstall-"+item, true, false, b.uninstallCmd(item, ""))
}

func (b *flowBuilder) status() *flowBuilder { return b.add("status", false, false, "status") }
func (b *flowBuilder) statusJSON() *flowBuilder {
	return b.add("status-json", false, false, "status --json")
}
func (b *flowBuilder) catalogJSON() *flowBuilder {
	return b.add("catalog-json", false, false, "catalog --json")
}

func (b *flowBuilder) build() Flow { return b.f }

// jsonc and text helpers shared by the seeded flows.
func file(path, content string) SeedEntry { return SeedEntry{Path: path, Content: content} }
func link(path, target string) SeedEntry  { return SeedEntry{Path: path, Link: target} }
func dir(path string) SeedEntry           { return SeedEntry{Path: path, Dir: true} }
