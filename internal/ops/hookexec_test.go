package ops

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/manifest"
)

// execHook is an exec-form hook op: command "agi" with args [hook <name>].
func execHook(path, matcher, name string) manifest.Op {
	op := itemHook(path, matcher, "agi")
	op.Args = []string{"hook", name}
	return op
}

func TestExecFormHookWritten(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	op := execHook(path, "Read", "guard")
	op.OnFailure = "block"
	apply(t, e, op)
	got := strings.Join(strings.Fields(read(t, path)), "")
	want := `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"agi","args":["hook","guard"],"onFailure":"block"}]}]}}`
	if got != want {
		t.Errorf("settings = %s", got)
	}
}

func TestExecFormHooksCoexist(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	a, b := execHook(path, "Read", "a"), execHook(path, "Read", "b")
	apply(t, e, a, b)
	text := read(t, path)
	if strings.Count(text, `"agi"`) != 2 || !strings.Contains(text, `"a"`) || !strings.Contains(text, `"b"`) {
		t.Fatalf("settings = %s", text)
	}
	for _, op := range []manifest.Op{a, b} {
		if p := mustPlan(t, e, op, nil); p.Action != ActionUnchanged {
			t.Errorf("re-plan of %v = %v", op.Args, p.Action)
		}
	}
	if manifest.OpKey(a) == manifest.OpKey(b) {
		t.Error("OpKey does not tell the entries apart")
	}
	var recA *manifest.Record
	for _, r := range records(t, e) {
		if len(r.Args) == 2 && r.Args[1] == "a" {
			recA = r
		}
	}
	if recA == nil {
		t.Fatal("no record for a")
	}
	if _, err := e.Uninstall(func(r *manifest.Record) bool { return r == nil || (len(r.Args) == 2 && r.Args[1] == "a") }, false); err != nil {
		t.Fatal(err)
	}
	text = read(t, path)
	if strings.Contains(text, `"a"`) || !strings.Contains(text, `"b"`) {
		t.Errorf("settings after uninstalling a = %s", text)
	}
}

func TestSwapShellFormToExecForm(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	apply(t, e, itemHook(path, "Read", `node "/x/old.mjs"`))
	old := records(t, e)[0]
	plan := []Planned{PlanRemoval(old), mustPlan(t, e, execHook(path, "Read", "guard"), nil)}
	res, err := e.ApplyPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 || len(res.Applied) != 2 {
		t.Fatalf("result = %+v", res)
	}
	got := read(t, path)
	if strings.Contains(got, "old.mjs") || !strings.Contains(got, `"args"`) {
		t.Errorf("settings = %s", got)
	}
	recs := records(t, e)
	if len(recs) != 1 || len(recs[0].Args) != 2 {
		t.Fatalf("records = %+v", recs)
	}
}

func TestExecFormRecordCarriesArgs(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	apply(t, e, execHook(path, "Read", "a"), execHook(path, "Read", "b"))
	recs := records(t, e)
	if len(recs) != 2 {
		t.Fatalf("records = %d", len(recs))
	}
	for _, r := range recs {
		if len(r.Args) != 2 || r.Args[0] != "hook" {
			t.Errorf("args = %v", r.Args)
		}
	}
	if manifest.RecordKey(recs[0]) == manifest.RecordKey(recs[1]) {
		t.Error("RecordKey does not tell the entries apart")
	}
	if !strings.Contains(manifest.RecordKey(recs[0]), "agi\x1fhook\x1f") {
		t.Errorf("RecordKey = %q", manifest.RecordKey(recs[0]))
	}
}

func TestNilArgsMatchesByCommandOnly(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	apply(t, e, execHook(path, "Read", "a"))
	if p := mustPlan(t, e, itemHook(path, "Read", "agi"), nil); p.Action != ActionUnchanged {
		t.Errorf("nil-args plan = %v, want unchanged", p.Action)
	}
	if p := mustPlan(t, e, execHook(path, "Read", "other"), nil); p.Action != ActionUpdate {
		t.Errorf("different args plan = %v, want update", p.Action)
	}
}
