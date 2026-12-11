package hookfixtures

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// wantCases is the number of recorded cases per suite. A re-record that changes a
// count must change it here too, so a lost or extra case never goes unnoticed.
var wantCases = map[string]int{
	"read-guard":     33,
	"commit-guard":   16,
	"brief-guard":    139,
	"planning-guard": 317,
	"shell-split":    26,
	StatuslineName:   25,
}

var (
	commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	namePattern   = regexp.MustCompile(`^\d{3}-[A-Za-z]\w*$`)
)

func fixtureDir(t *testing.T) string {
	t.Helper()
	dir, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSourcePinsTheRecording(t *testing.T) {
	dir := fixtureDir(t)
	src, err := LoadSource(dir)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := os.ReadFile(filepath.Join(dir, "..", "..", "tools", "golden", "TS_REF"))
	if err != nil {
		t.Fatal(err)
	}
	if src.TSRef != strings.TrimSpace(string(ref)) {
		t.Errorf("ts_ref = %q, tools/golden/TS_REF = %q", src.TSRef, strings.TrimSpace(string(ref)))
	}
	if !commitPattern.MatchString(src.TSCommit) {
		t.Errorf("ts_commit = %q, want a full commit hash", src.TSCommit)
	}
	if src.Node == "" || src.Tools["bash"] == "" || src.Tools["jq"] == "" || src.Tools["git"] == "" {
		t.Errorf("node %q and tools %v must all be pinned", src.Node, src.Tools)
	}
	if len(src.Cases) != len(wantCases) {
		t.Errorf("source.json counts %d suites, want %d", len(src.Cases), len(wantCases))
	}
	for name, want := range wantCases {
		if src.Cases[name] != want {
			t.Errorf("source.json counts %d %s cases, want %d", src.Cases[name], name, want)
		}
	}
	for _, name := range Suites() {
		if !sha256Pattern.MatchString(src.Assets[name+".mjs"]) {
			t.Errorf("assets/%s.mjs has no sha256 pin", name)
		}
	}
	script, err := os.ReadFile(filepath.Join(dir, "..", "..", filepath.FromSlash(src.StatuslineScript)))
	if err != nil {
		t.Fatal(err)
	}
	if sum := hashOf(script); sum != src.Assets["statusline.sh"] || sum != filepath.Base(src.StatuslineScript) {
		t.Errorf("%s hashes to %s, want assets/statusline.sh %s", src.StatuslineScript, sum, src.Assets["statusline.sh"])
	}
}

// checkTree loads a tree and every blob it names.
func checkTree(t *testing.T, dir, id, where string) {
	t.Helper()
	entries, err := LoadTree(dir, id)
	if err != nil {
		t.Errorf("%s: %v", where, err)
		return
	}
	for _, e := range entries {
		kinds := 0
		for _, set := range []bool{e.Dir, e.Blob != "", e.Link != "", e.Git != ""} {
			if set {
				kinds++
			}
		}
		if kinds != 1 || e.Path == "" || strings.HasPrefix(e.Path, "/") {
			t.Errorf("%s: tree %s entry %+v is not exactly one of dir, blob, link or git", where, id, e)
		}
		if e.Blob != "" {
			if _, err := LoadBlob(dir, e.Blob); err != nil {
				t.Errorf("%s: %v", where, err)
			}
		}
	}
}

// checkDenyOutput checks that a decide call's hook run printed what its result says:
// a PreToolUse deny with the result as reason, or nothing when the result is undefined.
func checkDenyOutput(t *testing.T, c Case, where string) {
	t.Helper()
	if c.Hook.ExitCode != 0 || c.Hook.Stderr != "" {
		t.Errorf("%s: hook exit %d stderr %q", where, c.Hook.ExitCode, c.Hook.Stderr)
	}
	if c.IsUndefined() {
		if c.Hook.Stdout != "" {
			t.Errorf("%s: undefined result but hook printed %q", where, c.Hook.Stdout)
		}
		return
	}
	reason, ok := c.ResultString()
	if !ok {
		t.Errorf("%s: decide returned %s, want a string or undefined", where, c.Result)
		return
	}
	var out struct {
		HookSpecificOutput struct {
			HookEventName            string `json:"hookEventName"`
			PermissionDecision       string `json:"permissionDecision"`
			PermissionDecisionReason string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(c.Hook.Stdout), &out); err != nil {
		t.Errorf("%s: hook stdout %q: %v", where, c.Hook.Stdout, err)
		return
	}
	h := out.HookSpecificOutput
	if h.HookEventName != "PreToolUse" || h.PermissionDecision != "deny" || h.PermissionDecisionReason != reason {
		t.Errorf("%s: hook printed %+v, want a PreToolUse deny with reason %q", where, h, reason)
	}
}

func TestEverySuiteParsesAndIsComplete(t *testing.T) {
	dir := fixtureDir(t)
	for _, name := range Suites() {
		t.Run(name, func(t *testing.T) {
			s, err := Load(dir, name)
			if err != nil {
				t.Fatal(err)
			}
			if s.Name != name || s.Test != "tests/"+name+".test.ts" || s.Asset != "assets/"+name+".mjs" {
				t.Errorf("suite header = %q %q %q", s.Name, s.Test, s.Asset)
			}
			if len(s.Cases) != wantCases[name] {
				t.Errorf("loaded %d cases, want %d", len(s.Cases), wantCases[name])
			}
			seen := map[string]bool{}
			hooks := 0
			for _, c := range s.Cases {
				where := name + "/" + c.Name
				if !namePattern.MatchString(c.Name) || seen[c.Name] {
					t.Errorf("%s: bad or repeated case name", where)
				}
				seen[c.Name] = true
				if !strings.HasPrefix(c.Src, s.Test+":") || c.Assert == "" || c.Test == "" {
					t.Errorf("%s: src %q, assert %q, test %q", where, c.Src, c.Assert, c.Test)
				}
				switch c.Kind {
				case KindCall:
					var args []json.RawMessage
					if c.Func == "" || c.Asset == "" || json.Unmarshal(c.Args, &args) != nil {
						t.Errorf("%s: call needs func, asset and an args array", where)
					}
					if (len(c.Result) == 0) == (c.Throws == "") {
						t.Errorf("%s: a call has exactly one of result and throws", where)
					}
					if c.Func == "decide" && c.Hook != nil {
						checkDenyOutput(t, c, where)
					}
				case KindSpawn:
					if len(c.Argv) < 2 || c.Argv[0] != "node" || c.Hook == nil {
						t.Errorf("%s: spawn needs node argv and a hook run", where)
					}
				default:
					t.Errorf("%s: unknown kind %q", where, c.Kind)
				}
				if c.Hook != nil {
					hooks++
					if _, ok := c.Hook.Env["PATH"]; ok {
						t.Errorf("%s: hook env records PATH", where)
					}
				}
				checkTree(t, dir, c.Tree, where)
			}
			if name != "shell-split" && hooks == 0 {
				t.Errorf("no hook runs recorded")
			}
		})
	}
}

func TestStatuslineParsesAndIsComplete(t *testing.T) {
	dir := fixtureDir(t)
	s, err := LoadStatusline(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Cases) != wantCases[StatuslineName] {
		t.Errorf("loaded %d status line cases, want %d", len(s.Cases), wantCases[StatuslineName])
	}
	seen := map[string]bool{}
	for _, c := range s.Cases {
		if c.Name == "" || seen[c.Name] {
			t.Errorf("bad or repeated case name %q", c.Name)
		}
		seen[c.Name] = true
		if c.Env["HOME"] != Placeholder+"/home" || !strings.HasPrefix(c.Cwd, Placeholder) {
			t.Errorf("%s: env %v cwd %q", c.Name, c.Env, c.Cwd)
		}
		if c.ExitCode != 0 || !strings.Contains(c.Stdout, "➜") {
			t.Errorf("%s: exit %d stdout %q", c.Name, c.ExitCode, c.Stdout)
		}
		checkTree(t, dir, c.Tree, c.Name)
	}
}

func TestLoadRejectsUnknownSuite(t *testing.T) {
	if _, err := Load(fixtureDir(t), "nope"); err == nil {
		t.Fatal("Load(nope) succeeded")
	}
}

func TestSandboxWritesTrees(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := fixtureDir(t)
	// The status line case with an untracked file: a git repository and a file in it.
	s, err := LoadStatusline(dir)
	if err != nil {
		t.Fatal(err)
	}
	var tree string
	for _, c := range s.Cases {
		if c.Name == "full-dirty-repo" {
			tree = c.Tree
		}
	}
	root := Sandbox(t, dir, tree)
	if _, err := os.Stat(filepath.Join(root, "project", "repo", ".git")); err != nil {
		t.Errorf("git repository not created: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "project", "repo", "new.txt")); err != nil || string(data) != "x\n" {
		t.Errorf("new.txt = %q, %v", data, err)
	}
	// Every planning-guard symlink resolves to a path in the new sandbox.
	p, err := Load(dir, "planning-guard")
	if err != nil {
		t.Fatal(err)
	}
	links := 0
	for _, c := range p.Cases {
		entries, err := LoadTree(dir, c.Tree)
		if err != nil {
			t.Fatal(err)
		}
		hasLink := false
		for _, e := range entries {
			hasLink = hasLink || e.Link != ""
		}
		if !hasLink {
			continue
		}
		root := Sandbox(t, dir, c.Tree)
		for _, e := range entries {
			if e.Link == "" {
				continue
			}
			links++
			target, err := os.Readlink(filepath.Join(root, filepath.FromSlash(e.Path)))
			if err != nil || filepath.ToSlash(target) != Expand(e.Link, root) || strings.Contains(target, Placeholder) {
				t.Errorf("%s: link %s -> %q, %v", c.Name, e.Path, target, err)
			}
		}
		break
	}
	if links == 0 {
		t.Error("no planning-guard case has a symlink to check")
	}
}

func TestExpandEnvIsSortedAndExpanded(t *testing.T) {
	got := ExpandEnv(map[string]string{"B": Placeholder + "/home", "A": "1"}, "/sb")
	if strings.Join(got, " ") != "A=1 B=/sb/home" {
		t.Errorf("ExpandEnv = %v", got)
	}
}
