package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

var stepNameRE = regexp.MustCompile(`^\d{2}-[a-z0-9-]+$`)

func TestFlowNamesUniquePerGroup(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range Flows() {
		if !slices.Contains([]string{groupSeeded, groupCLI, groupHandoff}, f.Group) {
			t.Errorf("flow %q has group %q", f.Name, f.Group)
		}
		key := f.Group + "/" + f.Name
		if seen[key] {
			t.Errorf("duplicate flow %q", key)
		}
		seen[key] = true
	}
}

func TestFlowStepsWellFormed(t *testing.T) {
	for _, f := range Flows() {
		names := make([]string, 0, len(f.Steps))
		for _, st := range f.Steps {
			names = append(names, st.Name)
			if !stepNameRE.MatchString(st.Name) {
				t.Errorf("%s: bad step name %q", f.Name, st.Name)
			}
			if st.Idempotent && !slices.Contains(st.Args, "--json") {
				t.Errorf("%s/%s: idempotent step without --json", f.Name, st.Name)
			}
		}
		if !slices.IsSorted(names) {
			t.Errorf("%s: steps not sorted: %v", f.Name, names)
		}
		if len(slices.Compact(slices.Clone(names))) != len(names) {
			t.Errorf("%s: duplicate step names: %v", f.Name, names)
		}
		for _, e := range f.Seed {
			if !strings.HasPrefix(e.Path, "HOME/") && !strings.HasPrefix(e.Path, "PROJECT/") {
				t.Errorf("%s: seed path %q", f.Name, e.Path)
			}
		}
	}
}

func installedItems(f Flow, wantProject bool) map[string]bool {
	out := map[string]bool{}
	for _, st := range f.Steps {
		if len(st.Args) >= 2 && st.Args[0] == "install" && slices.Contains(st.Args, "--project") == wantProject {
			out[st.Args[1]] = true
		}
	}
	return out
}

func flowByName(t *testing.T, name string) Flow {
	t.Helper()
	for _, f := range Flows() {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("missing flow %q", name)
	return Flow{}
}

func TestHandoffFlowsCoverItems(t *testing.T) {
	user := installedItems(flowByName(t, "handoff-user-full"), false)
	for _, it := range Items() {
		if !user[it] {
			t.Errorf("handoff-user-full does not install %q", it)
		}
	}
	allowed := []string{"model-ladder", "kaneo", "commit", "continue", "brief", "planning", "t3-code-integration", "figma-source-of-truth"}
	f := flowByName(t, "handoff-project-full")
	project := installedItems(f, true)
	for _, it := range allowed {
		if it == "model-ladder" {
			if !installedItems(f, false)[it] {
				t.Errorf("handoff-project-full does not install model-ladder at user scope")
			}
			continue
		}
		if !project[it] {
			t.Errorf("handoff-project-full does not install %q with --project", it)
		}
	}
	for it := range project {
		if !slices.Contains(allowed, it) {
			t.Errorf("project install of %q", it)
		}
	}
}

func TestFlowNamesExist(t *testing.T) {
	have := map[string]bool{}
	for _, f := range Flows() {
		have[f.Name] = true
	}
	for _, n := range []string{
		"seeded-jsonc-claude-settings", "seeded-jsonc-project-claude-settings", "seeded-jsonc-opencode",
		"seeded-symlinked-dotfiles", "seeded-broken-links", "seeded-user-edited", "seeded-existing-backups",
		"combo-t3-composed-user-claude", "combo-t3-first-project-codex", "combo-figma-on-off",
		"combo-shared-files-user", "combo-shared-files-project",
		"help", "content-empty", "content-installed", "bad-flags",
		"uninstall-edited-exit-3", "uninstall-runtime-exit-3",
		"handoff-user-full", "handoff-project-full",
	} {
		if !have[n] {
			t.Errorf("missing flow %q", n)
		}
	}
	for _, b := range badFlags {
		if b.src == "" {
			t.Errorf("bad flag %q has no source", b.slug)
		}
	}
}

func TestFlowsDeterministic(t *testing.T) {
	if !reflect.DeepEqual(Flows(), Flows()) {
		t.Fatal("Flows() differs between calls")
	}
	if got := ListCases(); got[0] != "base/model-ladder-user-claude" {
		t.Errorf("first case %q", got[0])
	}
}

func TestExpandPlaceholders(t *testing.T) {
	sb := &sandbox{home: "/h", project: "/p"}
	got := sb.expandArgs([]string{"--project", "{project}/missing", "{home}", "{home}/x:{project}"})
	want := []string{"--project", "/p/missing", "/h", "/h/x:/p"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if sb.expandArgs(nil) != nil {
		t.Error("nil args must stay nil")
	}
	if got := sb.expandArgs([]string{}); got == nil || len(got) != 0 {
		t.Error("empty args must stay empty, not nil")
	}
}

func TestWriteFlowSeed(t *testing.T) {
	root := t.TempDir()
	sb := &sandbox{root: root, home: filepath.Join(root, "home"), project: filepath.Join(root, "project")}
	for _, d := range []string{sb.home, sb.project} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	err := writeFlowSeed(sb, []SeedEntry{
		{Path: "HOME/a/b.txt", Content: "plain"},
		{Path: "HOME/bin/run.sh", Content: "#!/bin/sh\n", Exec: true},
		{Path: "PROJECT/d", Dir: true},
		{Path: "HOME/rel", Link: "../a/b.txt"},
		{Path: "HOME/abs", Link: "{home}/a/b.txt"},
		{Path: "HOME/dangling", Link: "missing"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Windows reports 0666 and no exec bit, so the modes are compared elsewhere only.
	if info, err := os.Stat(filepath.Join(sb.home, "a", "b.txt")); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o644) {
		t.Errorf("plain file: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(sb.home, "bin", "run.sh")); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o755) {
		t.Errorf("exec file: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(sb.project, "d")); err != nil || !info.IsDir() {
		t.Errorf("dir: %v %v", info, err)
	}
	for name, want := range map[string]string{
		"rel": "../a/b.txt", "abs": filepath.Join(sb.home, "a", "b.txt"), "dangling": "missing",
	} {
		if got, err := os.Readlink(filepath.Join(sb.home, name)); err != nil || filepath.ToSlash(got) != filepath.ToSlash(want) {
			t.Errorf("link %s = %q, %v; want %q", name, got, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(sb.home, "dangling")); err == nil {
		t.Error("dangling link resolves")
	}
	if err := writeFlowSeed(sb, []SeedEntry{{Path: "ELSEWHERE/x"}}); err == nil {
		t.Error("bad seed key accepted")
	}
}

func TestApplyEdits(t *testing.T) {
	root := t.TempDir()
	sb := &sandbox{root: root, home: filepath.Join(root, "home"), project: filepath.Join(root, "project")}
	if err := os.Mkdir(sb.home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applyEdits(sb, []FlowEdit{{Path: "HOME/missing", Content: "x", Append: true}}); err == nil {
		t.Fatal("append to a missing file must fail")
	}
	if err := applyEdits(sb, []FlowEdit{
		{Path: "HOME/d/f", Content: "one\n"},
		{Path: "HOME/d/f", Content: "two\n", Append: true},
	}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(sb.home, "d", "f")); string(data) != "one\ntwo\n" {
		t.Errorf("content %q", data)
	}
}

func TestParseGroup(t *testing.T) {
	for in, want := range map[string][]string{"": Groups(), "all": Groups(), "cli": {"cli"}, "base": {"base"}} {
		got, err := parseGroup(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("parseGroup(%q) = %v, %v", in, got, err)
		}
	}
	if _, err := parseGroup("nope"); err == nil {
		t.Error("unknown group accepted")
	}
	var stderr bytes.Buffer
	if code := run([]string{"record", "--group", "nope"}, &bytes.Buffer{}, &stderr); code != 2 {
		t.Errorf("exit = %d, want 2 (%s)", code, stderr.String())
	}
}

func TestHandoffTreeOnlyOnLastInstallAndReapply(t *testing.T) {
	for _, f := range FlowsIn(groupHandoff) {
		var installs []FlowStep
		for _, st := range f.Steps {
			if len(st.Args) > 0 && st.Args[0] == "install" && !st.Idempotent {
				installs = append(installs, st)
			}
			if st.Idempotent && !st.Tree {
				t.Errorf("%s/%s: reapply without tree", f.Name, st.Name)
			}
		}
		for i, st := range installs {
			if want := i == len(installs)-1; st.Tree != want {
				t.Errorf("%s/%s: Tree = %v, want %v", f.Name, st.Name, st.Tree, want)
			}
		}
	}
}

func TestWriteFlowJSONAndEdits(t *testing.T) {
	n, root := newTestNormalizer(t)
	dir := t.TempDir()
	f := Flow{Group: groupSeeded, Name: "x", Seed: []SeedEntry{
		{Path: "HOME/z", Content: "z"},
		{Path: "HOME/b/2025-01-01T00-00-00-000Z/f", Content: "f"},
		{Path: "HOME/a", Link: "t"},
	}, Steps: []FlowStep{{Name: "01-edit"}}}
	n.LearnStamps(f.Seed[1].Path)
	if err := writeFlowJSON(dir, f, n); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "scenario.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Name, Group string
		Seed, Steps []string
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Seed, []string{"HOME/a", "HOME/b/<STAMP>/f", "HOME/z"}) || !slices.Equal(got.Steps, []string{"00-seed", "01-edit"}) || got.Group != groupSeeded {
		t.Errorf("scenario.json = %s", data)
	}

	step := filepath.Join(dir, "01-edit")
	if err := os.Mkdir(step, 0o755); err != nil {
		t.Fatal(err)
	}
	edits := []FlowEdit{{Path: "HOME/f", Content: "see " + filepath.ToSlash(root) + "/home\n", Append: true}, {Path: "PROJECT/g", Content: "x"}}
	if err := writeEdits(step, edits, n); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(filepath.Join(step, "edits.json"))
	if err != nil {
		t.Fatal(err)
	}
	var list []struct {
		Path, Content string
		Append        bool
	}
	if err := json.Unmarshal(data, &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Path != "HOME/f" || list[0].Content != "see <HOME>\n" || !list[0].Append || list[1].Append {
		t.Errorf("edits.json = %s", data)
	}
	if err := writeEdits(filepath.Join(dir, "02-none"), nil, n); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "02-none")); err == nil {
		t.Error("edits.json written for a step without edits")
	}
}
