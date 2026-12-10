package hookcmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// setGoos makes the package behave as on os for the rest of the test.
func setGoos(t *testing.T, os string) {
	t.Helper()
	old := goos
	goos = os
	t.Cleanup(func() { goos = old })
}

// testEnv is a temp HOME with its Paths and an Engine whose state lives under it. It sets goos
// to "linux" so the logic tests run the POSIX shim path on every OS.
func testEnv(t *testing.T) (paths.Paths, *ops.Engine, string) {
	t.Helper()
	setGoos(t, "linux")
	home := t.TempDir()
	p := paths.New(map[string]string{"HOME": home}, paths.Posix(), func() string { return home })
	return p, &ops.Engine{Paths: p, Version: "9.9.9"}, home
}

func applyOps(t *testing.T, e *ops.Engine, list ...manifest.Op) {
	t.Helper()
	var plan []ops.Planned
	for _, op := range list {
		pl, err := e.PlanOp(op, nil)
		if err != nil {
			t.Fatal(err)
		}
		plan = append(plan, pl)
	}
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
}

func userHook(settings, event, name, item string) Hook {
	return Hook{Runtime: "claude", Component: "hooks", Item: item, Settings: settings, Event: event, Matcher: "Read", Name: name, Scope: ScopeUser}
}

func TestIsGuardEvent(t *testing.T) {
	for event, want := range map[string]bool{"PreToolUse": true, "PermissionRequest": true, "PostToolUse": false, "SessionStart": false, "": false} {
		if got := IsGuardEvent(event); got != want {
			t.Errorf("IsGuardEvent(%q) = %v", event, got)
		}
	}
}

func TestShimPath(t *testing.T) {
	p, _, home := testEnv(t)
	want := filepath.Join(home, ".local", "share", "agent-config", "bin", "agi")
	if got := ShimPath(p); got != want {
		t.Errorf("ShimPath = %q, want %q", got, want)
	}
	xdg := paths.New(map[string]string{"HOME": home, "XDG_DATA_HOME": "/x"}, paths.Posix(), nil)
	if got := ShimPath(xdg); got != filepath.Join("/x", "agent-config", "bin", "agi") {
		t.Errorf("XDG ShimPath = %q", got)
	}
	setGoos(t, "windows")
	if got := ShimPath(p); !strings.HasSuffix(got, "agi.exe") {
		t.Errorf("windows ShimPath = %q", got)
	}
}

func TestHookOp(t *testing.T) {
	p, _, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	shim := ShimPath(p)
	cases := []struct {
		name      string
		hook      Hook
		command   string
		onFailure string
	}{
		{"user guard", userHook(settings, "PreToolUse", "guard", "commit@user"), shim, "block"},
		{"user permission request", userHook(settings, "PermissionRequest", "perm", "commit@user"), shim, "block"},
		{"user non-guard", userHook(settings, "PostToolUse", "after", "commit@user"), shim, ""},
		{"project guard", Hook{Runtime: "claude", Settings: settings, Event: "PreToolUse", Name: "guard", Scope: ScopeProject}, "agi", "block"},
		{"project non-guard", Hook{Runtime: "claude", Settings: settings, Event: "SessionStart", Name: "start", Scope: ScopeProject}, "agi", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			op := c.hook.Op(p)
			if op.Kind != manifest.KindJSONHook || op.Path != settings || op.Event != c.hook.Event || op.Matcher != c.hook.Matcher {
				t.Errorf("op = %+v", op)
			}
			if op.Command != c.command || op.OnFailure != c.onFailure {
				t.Errorf("command %q onFailure %q, want %q %q", op.Command, op.OnFailure, c.command, c.onFailure)
			}
			if !reflect.DeepEqual(op.Args, []string{"hook", c.hook.Name}) {
				t.Errorf("args = %v", op.Args)
			}
			if op.Item != c.hook.Item || op.Component != c.hook.Component || op.Runtime != c.hook.Runtime {
				t.Errorf("op identity = %+v", op)
			}
		})
	}
}

// TestAppliedShape applies the entries and compares the settings file with the JSON shape
// in docs/windows.md.
func TestAppliedShape(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	applyOps(t, e,
		userHook(settings, "PreToolUse", "guard", "commit@user").Op(p),
		userHook(settings, "PostToolUse", "after", "commit@user").Op(p),
		Hook{Runtime: "claude", Settings: settings, Event: "PermissionRequest", Matcher: "Bash", Name: "perm", Scope: ScopeProject}.Op(p),
	)
	data, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"shell"`) {
		t.Errorf("settings has a shell field: %s", data)
	}
	entry := func(m map[string]any) map[string]any { return m }
	group := func(matcher string, e map[string]any) []any {
		return []any{map[string]any{"matcher": matcher, "hooks": []any{entry(e)}}}
	}
	shim := ShimPath(p)
	want := map[string]any{"hooks": map[string]any{
		"PreToolUse":        group("Read", map[string]any{"type": "command", "command": shim, "args": []any{"hook", "guard"}, "onFailure": "block"}),
		"PostToolUse":       group("Read", map[string]any{"type": "command", "command": shim, "args": []any{"hook", "after"}}),
		"PermissionRequest": group("Bash", map[string]any{"type": "command", "command": "agi", "args": []any{"hook", "perm"}, "onFailure": "block"}),
	}}
	var got map[string]any
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %s", data)
	}
}

func TestOnlyPortedGuardsAreInstalled(t *testing.T) {
	// Install writes no entry for a guard this build cannot run; every guard is ported.
	for name, want := range map[string]bool{"read-guard": true, "commit-guard": true, "brief-guard": true, "planning-guard": true} {
		if got := Implemented(name); got != want {
			t.Errorf("Implemented(%q) = %v, want %v", name, got, want)
		}
	}
}
