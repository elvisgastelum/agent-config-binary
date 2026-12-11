package hookcmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

const statusLineItem = "statusline"

// statusLineOp is the statusLine json-set op that points Claude Code at the shim of p.
func statusLineOp(p paths.Paths, settings string) manifest.Op {
	return manifest.Op{
		Kind:      manifest.KindJSONSet,
		Runtime:   "claude",
		Component: "catalog",
		Path:      settings,
		Label:     "statusLine command",
		Item:      statusLineItem,
		Pointer:   StatusLinePointer,
		Value:     StatusLineValue(p),
	}
}

// statusLineWithCommand is a statusLine json-set op whose command is command, not the shim.
func statusLineWithCommand(settings, command string) manifest.Op {
	return manifest.Op{
		Kind:      manifest.KindJSONSet,
		Runtime:   "claude",
		Component: "catalog",
		Path:      settings,
		Label:     "statusLine command",
		Item:      statusLineItem,
		Pointer:   StatusLinePointer,
		Value: jsonc.NewObject(
			jsonc.Member{Key: "type", Value: jsonc.NewString("command")},
			jsonc.Member{Key: "command", Value: jsonc.NewString(command)},
		),
	}
}

// statusLineRecord returns the statusLine record in the manifest, or nil.
func statusLineRecord(t *testing.T, e *ops.Engine) *manifest.Record {
	t.Helper()
	m, err := manifest.Load(e.Paths.StatePaths().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range m.Records {
		if r.Kind == manifest.KindJSONSet && r.Item != nil && *r.Item == statusLineItem {
			return r
		}
	}
	return nil
}

func TestStatusLineCommand(t *testing.T) {
	setGoos(t, "linux")
	if got := StatusLineCommand("/x/agi"); got != `"/x/agi" statusline` {
		t.Errorf("command = %q", got)
	}
	shim := "/x/agi"
	p, _, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	if !opRunsShim(shim, manifest.Op{Kind: manifest.KindJSONSet, Pointer: StatusLinePointer, Value: jsonc.NewObject(
		jsonc.Member{Key: "type", Value: jsonc.NewString("command")},
		jsonc.Member{Key: "command", Value: jsonc.NewString(StatusLineCommand(shim))},
	)}) {
		t.Error("statusLine running the shim not detected")
	}
	if opRunsShim(shim, statusLineWithCommand(settings, `bash "/x/statusline.sh"`)) {
		t.Error("non-shim statusLine detected as running the shim")
	}
	other := statusLineOp(p, settings)
	other.Pointer = []string{"other"}
	if opRunsShim(ShimPath(p), other) {
		t.Error("json-set at another pointer detected as running the shim")
	}
}

func TestReconcileStatusLineOnly(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	pl, err := e.PlanOp(statusLineOp(p, settings), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 2 || plan[0].Op.Item != ShimItem || plan[1].Op.Item != statusLineItem {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestReconcileStatusLineWithHookOrder(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	hook, err := e.PlanOp(userHook(settings, "PreToolUse", "a", hookItem("a")).Op(p), nil)
	if err != nil {
		t.Fatal(err)
	}
	sl, err := e.PlanOp(statusLineOp(p, settings), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string][]ops.Planned{
		"hook first":       {hook, sl},
		"statusLine first": {sl, hook},
	} {
		t.Run(name, func(t *testing.T) {
			plan, err := ReconcilePlan(e, in, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan) != 3 || plan[0].Op.Item != ShimItem || plan[0].Action != ops.ActionCreate {
				t.Fatalf("plan = %+v", plan)
			}
			if plan[1].Op.Item != in[0].Op.Item || plan[2].Op.Item != in[1].Op.Item {
				t.Errorf("order changed: %+v", plan)
			}
		})
	}
}

func TestReconcileDropsCurrentShimRemovalForStatusLine(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	pl, err := e.PlanOp(statusLineOp(p, settings), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	rec := shimRecord(t, e)
	if rec == nil {
		t.Fatal("no shim record after apply")
	}
	m, err := manifest.Load(e.Paths.StatePaths().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = ReconcilePlan(e, []ops.Planned{ops.PlanRemoval(rec)}, m.Records)
	if err != nil {
		t.Fatal(err)
	}
	shims := 0
	for _, pl := range plan {
		if pl.Action == ops.ActionRemove {
			t.Errorf("removal left in plan: %+v", pl)
		}
		if pl.Op.Kind == manifest.KindFile && pl.Op.Item == ShimItem {
			shims++
		}
	}
	if shims != 1 {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestReconcileNonShimStatusLine(t *testing.T) {
	_, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	pl, err := e.PlanOp(statusLineWithCommand(settings, `bash "/x/statusline.sh"`), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan) != 1 || plan[0].Op.Item == ShimItem {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestStatusLineShimPathChange(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	pl, err := e.PlanOp(statusLineOp(p, settings), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	oldShim := ShimPath(p)
	oldRec := statusLineRecord(t, e)
	if oldRec == nil {
		t.Fatal("no statusLine record after apply")
	}

	// The data dir moves between runs.
	p2 := paths.New(map[string]string{"HOME": home, "XDG_DATA_HOME": filepath.Join(home, "other-data")}, paths.Posix(), func() string { return home })
	e2 := &ops.Engine{Paths: p2, Version: "9.9.9"}
	newShim := ShimPath(p2)
	if newShim == oldShim {
		t.Skip("shim path does not follow XDG_DATA_HOME")
	}
	m, err := manifest.Load(e2.Paths.StatePaths().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	pl2, err := e2.PlanOp(statusLineOp(p2, settings), oldRec)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = ReconcilePlan(e2, []ops.Planned{pl2}, m.Records)
	if err != nil {
		t.Fatal(err)
	}
	installed, removedOld := false, false
	for _, pl := range plan {
		if pl.Action != ops.ActionRemove && pl.Op.Kind == manifest.KindFile && pl.Op.Path == newShim {
			installed = true
		}
		if pl.Action == ops.ActionRemove && pl.Record != nil && isShimRecord(pl.Record) && pl.Record.Path == oldShim {
			removedOld = true
		}
	}
	if !installed || !removedOld {
		t.Fatalf("installed new shim %v, removed old shim %v: plan = %+v", installed, removedOld, plan)
	}
}

func TestPruneShimWithStatusLine(t *testing.T) {
	p, e, home := testEnv(t)
	settings := filepath.Join(home, ".claude", "settings.json")
	pl, err := e.PlanOp(statusLineOp(p, settings), nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := ReconcilePlan(e, []ops.Planned{pl}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	shim := ShimPath(p)

	if res, err := PruneShim(e, false); err != nil || len(res) != 0 {
		t.Fatalf("prune with statusLine installed: %v %v", res, err)
	}
	if shimRecord(t, e) == nil {
		t.Fatal("shim removed while statusLine runs it")
	}

	uninstallItem(t, e, statusLineItem)
	res, err := PruneShim(e, false)
	if err != nil || len(res) != 1 {
		t.Fatalf("prune after uninstall: %v %v", res, err)
	}
	if _, err := os.Stat(shim); !os.IsNotExist(err) {
		t.Errorf("shim file remains: %v", err)
	}
}

func TestStatusLineCommandWindows(t *testing.T) {
	setGoos(t, "windows")
	cases := []struct{ name, shim, want string }{
		{"plain drive path", `C:\Users\jane\.local\share\agent-config\bin\agi.exe`, `C:/Users/jane/.local/share/agent-config/bin/agi.exe statusline`},
		{"short-name tilde", `C:\Users\RUNNER~1\x\agi.exe`, `C:/Users/RUNNER~1/x/agi.exe statusline`},
		{"space", `C:\Users\Jane Doe\.local\bin\agi.exe`, `'C:/Users/Jane Doe/.local/bin/agi.exe' statusline`},
		{"single quote", `C:\Users\O'Brien\agi.exe`, `'C:/Users/O'\''Brien/agi.exe' statusline`},
		{"parentheses and space", `C:\Program Files (x86)\agi\agi.exe`, `'C:/Program Files (x86)/agi/agi.exe' statusline`},
		{"parentheses", `C:\tools(x)\agi.exe`, `'C:/tools(x)/agi.exe' statusline`},
		{"unc", `\\server\share\bin\agi.exe`, `//server/share/bin/agi.exe statusline`},
		{"unc admin share", `\\localhost\C$\bin\agi.exe`, `'//localhost/C$/bin/agi.exe' statusline`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := StatusLineCommand(c.shim); got != c.want {
				t.Errorf("StatusLineCommand = %q, want %q", got, c.want)
			}
			value := jsonc.NewObject(
				jsonc.Member{Key: "type", Value: jsonc.NewString("command")},
				jsonc.Member{Key: "command", Value: jsonc.NewString(StatusLineCommand(c.shim))},
			)
			if !statusLineRunsShim(c.shim, StatusLinePointer, value) {
				t.Error("statusLineRunsShim = false")
			}
			op := manifest.Op{Kind: manifest.KindJSONSet, Pointer: StatusLinePointer, Value: value}
			if !opRunsShim(c.shim, op) {
				t.Error("opRunsShim = false")
			}
		})
	}
	for _, os := range []string{"linux", "darwin"} {
		t.Run(os, func(t *testing.T) {
			setGoos(t, os)
			want := `"/home/Jane Doe/x/agi" statusline`
			if got := StatusLineCommand("/home/Jane Doe/x/agi"); got != want {
				t.Errorf("StatusLineCommand = %q, want %q", got, want)
			}
		})
	}
}
