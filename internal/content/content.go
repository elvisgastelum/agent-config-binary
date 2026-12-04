// Package content renders the embedded Markdown templates in content/ into the text each
// runtime receives: the ladder skill, the instructions block and the agent prompts. Rendered
// text is byte-identical to the TypeScript CLI's.
package content

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"sync"
	"text/template"

	root "github.com/elvisgastelum/agent-config/content"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// sharedDir holds fragment files that contain only {{define}} blocks.
const sharedDir = "shared"

// templateSuffix ends every template file name.
const templateSuffix = ".md.tmpl"

// funcs names the constants a template interpolates instead of spelling them out.
var funcs = template.FuncMap{
	"agentName": func(role, tier any) string {
		return tiers.AgentName(tiers.Role(fmt.Sprint(role)), tiers.Tier(fmt.Sprint(tier)))
	},
	"orchestrator": func() string { return tiers.Orchestrator },
	"scribe":       func() string { return Scribe },
	"commitWriter": func() string { return CommitWriter },
	"skillName":    func() string { return SkillName },
}

var cache sync.Map // template path -> *template.Template

func parse(p string) (*template.Template, error) {
	if t, ok := cache.Load(p); ok {
		return t.(*template.Template), nil
	}
	t, err := template.New(path.Base(p)).Funcs(funcs).Option("missingkey=error").
		ParseFS(root.FS, p, sharedDir+"/*"+templateSuffix)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	cache.Store(p, t)
	return t, nil
}

// Render executes the template at p (relative to the content directory, such as
// "ladder/skill.md.tmpl") with data. Every fragment in shared/ is available to it, and a
// missing key is an error.
func Render(p string, data any) (string, error) {
	t, err := parse(p)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.ExecuteTemplate(&b, path.Base(p), data); err != nil {
		return "", fmt.Errorf("render %s: %w", p, err)
	}
	return b.String(), nil
}

// MustRender is Render that panics on error. The templates are embedded and fixed, so an
// error is a bug that the tests catch.
func MustRender(p string, data any) string {
	s, err := Render(p, data)
	if err != nil {
		panic(err)
	}
	return s
}

// Kind says what an output installs as.
type Kind string

// Output kinds.
const (
	KindSkill Kind = "skill"
	KindAgent Kind = "agent"
	KindBlock Kind = "block"
)

// Output is one installed text: a skill, an agent prompt or an instructions block, and the
// template that renders it. An agent name may hold "<rung>" when its tiers share a template.
type Output struct {
	Kind     Kind
	Name     string
	Template string
}

// LadderOutputs lists every text the ladder item installs.
var LadderOutputs = ladderOutputs()

func ladderOutputs() []Output {
	outs := []Output{
		{KindSkill, SkillName, "ladder/skill.md.tmpl"},
		{KindBlock, SkillName, "ladder/block.md.tmpl"},
	}
	for _, r := range tiers.Roles {
		outs = append(outs, Output{KindAgent, tiers.AgentName(r, "<rung>"), "ladder/agent-" + string(r) + templateSuffix})
	}
	return append(outs, Output{KindAgent, tiers.Orchestrator, "ladder/orchestrator.md.tmpl"})
}

// SharedFragments lists the fragment files in shared/, which no output renders directly.
func SharedFragments() []string {
	var out []string
	entries, _ := fs.ReadDir(root.FS, sharedDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), templateSuffix) {
			out = append(out, sharedDir+"/"+e.Name())
		}
	}
	return out
}

// CheckOutputs verifies that every template under content/dir is used by exactly one output
// and that every output of that dir names a template that exists. The shared dir holds
// fragments and is exempt from the one-output rule.
func CheckOutputs(dir string, outputs []Output) error {
	var errs []error
	uses := map[string]int{}
	for _, o := range outputs {
		if !strings.HasPrefix(o.Template, dir+"/") {
			continue
		}
		uses[o.Template]++
		if _, err := fs.Stat(root.FS, o.Template); err != nil {
			errs = append(errs, fmt.Errorf("output %s %q names a missing template %s", o.Kind, o.Name, o.Template))
		}
	}
	err := fs.WalkDir(root.FS, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, templateSuffix) || dir == sharedDir || strings.HasPrefix(p, sharedDir+"/") {
			return nil
		}
		switch n := uses[p]; {
		case n == 0:
			errs = append(errs, fmt.Errorf("template %s is used by no output", p))
		case n > 1:
			errs = append(errs, fmt.Errorf("template %s is used by %d outputs", p, n))
		}
		return nil
	})
	if err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}
