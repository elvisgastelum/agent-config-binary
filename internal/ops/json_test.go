package ops

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
)

func jv(t *testing.T, text string) *jsonc.Value {
	t.Helper()
	v, err := jsonc.ParseJSON("v", text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func setOp(t *testing.T, path string, pointer []string, value string) manifest.Op {
	return manifest.Op{Kind: manifest.KindJSONSet, Runtime: "claude", Component: "settings", Path: path, Label: "set", Pointer: pointer, Value: jv(t, value)}
}

func hookOp(path, matcher, command string) manifest.Op {
	return manifest.Op{Kind: manifest.KindJSONHook, Runtime: "claude", Component: "hooks", Path: path, Label: "hook", Event: "PreToolUse", Matcher: matcher, Command: command}
}

func uninstallAll(t *testing.T, e *Engine, force bool) []UndoResult {
	t.Helper()
	res, err := e.Uninstall(func(*manifest.Record) bool { return true }, force)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestJSONRestoresSettingsExactly(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	settings := "{\n  \"env\": { \"FOO\": \"1\" },\n  \"hooks\": {\n    \"PreToolUse\": [{ \"matcher\": \"Bash\", \"hooks\": [{ \"type\": \"command\", \"command\": \"other\" }] }]\n  }\n}\n"
	put(t, path, settings)
	apply(t, e,
		setOp(t, path, []string{"env", "AGENT_CONFIG_MIN_LINES"}, `"350"`),
		hookOp(path, "Read", "guard.mjs"),
	)
	got := read(t, path)
	if !strings.Contains(got, "AGENT_CONFIG_MIN_LINES") || !strings.Contains(got, "guard.mjs") {
		t.Fatalf("applied = %s", got)
	}
	for _, r := range uninstallAll(t, e, false) {
		if r.Outcome == UndoKeptModified {
			t.Errorf("kept modified: %+v", r)
		}
	}
	// Semantically identical: removing a key may reformat the object it sat in.
	if jsonc.CanonicalJSON(jv(t, read(t, path))) != jsonc.CanonicalJSON(jv(t, settings)) {
		t.Errorf("settings = %q", read(t, path))
	}
}

func TestJSONCreatedFileDroppedWithFolder(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	apply(t, e,
		setOp(t, path, []string{"env", "A"}, `"1"`),
		hookOp(path, "Read", "guard.mjs"),
	)
	recs := records(t, e)
	if recs[0].CreatedFile == nil || !*recs[0].CreatedFile || recs[0].ExistingDepth == nil || *recs[0].ExistingDepth != 0 {
		t.Fatalf("set record = %+v", recs[0])
	}
	if recs[1].HookCreated == nil || *recs[1].HookCreated != manifest.HookCreatedHooks {
		t.Fatalf("hook record = %+v", recs[1])
	}
	for _, r := range recs {
		if s, _ := e.RecordState(r); s != StateOK {
			t.Errorf("state %s = %v", r.Kind, s)
		}
	}
	uninstallAll(t, e, false)
	if _, err := os.Stat(path); err == nil {
		t.Error("created settings.json kept")
	}
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Error("created .claude kept")
	}
}

func TestJSONKeepsFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no POSIX permission bits")
	}
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	put(t, path, "{ \"env\": { \"TOKEN\": \"s3cret\" } }\n")
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	apply(t, e, setOp(t, path, []string{"env", "A"}, `"1"`))
	mode := func() os.FileMode {
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	if mode() != 0o600 {
		t.Errorf("after install mode = %v", mode())
	}
	uninstallAll(t, e, false)
	if mode() != 0o600 {
		t.Errorf("after uninstall mode = %v", mode())
	}
}

func TestJSONHookKeepsCommentsAndFormatting(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	original := "{\n\t// my hooks\n\t\"hooks\": {\n\t\t\"PreToolUse\": [\n\t\t\t// guard rm\n\t\t\t{ \"matcher\": \"Bash\", \"hooks\": [{ \"type\": \"command\", \"command\": \"rm-guard\" }] }\n\t\t],\n\t\t\"Stop\": []\n\t}\n}\n"
	put(t, path, original)
	apply(t, e, hookOp(path, "Bash", "read-guard.mjs"))
	applied := read(t, path)
	for _, want := range []string{
		"// guard rm",
		`{ "matcher": "Bash", "hooks": [{ "type": "command", "command": "rm-guard" }, {"type":"command","command":"read-guard.mjs"}] }`,
		"read-guard.mjs",
	} {
		if !strings.Contains(applied, want) {
			t.Errorf("applied lacks %q:\n%s", want, applied)
		}
	}
	if n := strings.Count(applied, `"matcher"`); n != 1 {
		t.Errorf("hook not appended into the Bash group (%d groups):\n%s", n, applied)
	}
	if rec := records(t, e)[0]; rec.HookCreated == nil || *rec.HookCreated != manifest.HookCreatedEntry {
		t.Errorf("hookCreated = %v", rec.HookCreated)
	}
	uninstallAll(t, e, false)
	if read(t, path) != original {
		t.Errorf("settings = %q", read(t, path))
	}
}

func TestJSONHookKeepsUsersEmptyEvent(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	put(t, path, "{\n  \"hooks\": {\n    \"PreToolUse\": []\n  }\n}\n")
	apply(t, e, hookOp(path, "Read", "g"))
	if rec := records(t, e)[0]; rec.HookCreated == nil || *rec.HookCreated != manifest.HookCreatedGroup {
		t.Errorf("hookCreated = %v", rec.HookCreated)
	}
	uninstallAll(t, e, false)
	root := jv(t, read(t, path))
	got, ok := jsonc.GetAt(root, []string{"hooks", "PreToolUse"})
	if !ok || got.Kind != jsonc.Array || len(got.Items) != 0 {
		t.Errorf("settings = %q", read(t, path))
	}
}

func TestJSONUndoInvalidJSONErrors(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	apply(t, e, hookOp(path, "Read", "g"))
	put(t, path, "{ not json")
	rec := records(t, e)[0]
	_, err := e.UndoRecord(rec, false)
	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Errorf("err = %v", err)
	}
}

func TestJSONRequireParent(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	op := setOp(t, path, []string{"agent", "review-risk", "model"}, `"m"`)
	op.RequireParent = true
	if p := mustPlan(t, e, op, nil); p.Action != ActionSkip || p.Reason != "not installed" {
		t.Errorf("missing file: %+v", p)
	}
	put(t, path, "{\n  // keep me\n  \"agent\": {\n    \"review-risk\": { \"mode\": \"subagent\" }\n  }\n}\n")
	if p := mustPlan(t, e, op, nil); p.Action != ActionCreate {
		t.Errorf("parent present: %+v", p)
	}
	other := op
	other.Pointer = []string{"agent", "review-other", "model"}
	if p := mustPlan(t, e, other, nil); p.Action != ActionSkip {
		t.Errorf("parent absent: %+v", p)
	}
	apply(t, e, op)
	got := read(t, path)
	if !strings.Contains(got, "// keep me") || !strings.Contains(got, `"model": "m"`) {
		t.Errorf("applied = %s", got)
	}
	if p := mustPlan(t, e, op, nil); p.Action != ActionUnchanged {
		t.Errorf("again: %+v", p)
	}
	uninstallAll(t, e, false)
	if got := read(t, path); !strings.Contains(got, "// keep me") || strings.Contains(got, "model") {
		t.Errorf("restored = %q", got)
	}
}

func TestJSONSetPrevKeepsOrderAndNumbers(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	original := "{\n  \"a\": { \"z\": 1.50, \"b\": 1e3, \"y\": [1, 2.0] }\n}\n"
	put(t, path, original)
	apply(t, e, setOp(t, path, []string{"a"}, `{"new":true}`))
	if got := read(t, path); !strings.Contains(got, `"new": true`) {
		t.Fatalf("applied = %s", got)
	}
	prev := records(t, e)[0].Prev
	if prev == nil || !prev.Present {
		t.Fatalf("prev = %+v", prev)
	}
	z, _ := prev.Value.Get("z")
	b, _ := prev.Value.Get("b")
	if prev.Value.Members[0].Key != "z" || z.Num != "1.5" || b.Num != "1000" {
		t.Fatalf("prev = %q %q key %s", z.Num, b.Num, prev.Value.Members[0].Key)
	}
	r := uninstallAll(t, e, false)
	if r[0].Outcome != UndoRestored {
		t.Errorf("outcome = %v", r[0].Outcome)
	}
	restored := read(t, path)
	// Like JSON.parse in TypeScript, the parser reads numbers as values: 1.50 comes back 1.5.
	for _, want := range []string{"1.5", "1000"} {
		if !strings.Contains(restored, want) {
			t.Errorf("restored lacks %s: %s", want, restored)
		}
	}
	if iz, ib := strings.Index(restored, `"z"`), strings.Index(restored, `"b"`); iz < 0 || ib < iz {
		t.Errorf("key order lost: %s", restored)
	}
}

func TestJSONSetChangedIsKept(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	apply(t, e, setOp(t, path, []string{"k"}, `1`))
	put(t, path, "{\"k\": 2}\n")
	rec := records(t, e)[0]
	if s, _ := e.RecordState(rec); s != StateDrifted {
		t.Errorf("state = %v", s)
	}
	res, err := e.UndoRecord(rec, false)
	if err != nil || res.Outcome != UndoKeptModified || res.Note != "value changed since install; left as is" {
		t.Errorf("res = %+v err = %v", res, err)
	}
	res, err = e.UndoRecord(rec, true)
	if err != nil || res.Outcome != UndoRemoved {
		t.Errorf("forced res = %+v err = %v", res, err)
	}
}

func TestJSONHookUndoAlreadyGone(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	apply(t, e, hookOp(path, "Read", "g"))
	rec := records(t, e)[0]
	put(t, path, "{\"keep\": 1}\n")
	if s, _ := e.RecordState(rec); s != StateMissing {
		t.Errorf("state = %v", s)
	}
	res, err := e.UndoRecord(rec, false)
	if err != nil || res.Outcome != UndoAlreadyGone {
		t.Errorf("res = %+v err = %v", res, err)
	}
}

func TestJSONHookSwapReplacesOldInOneWrite(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	writes := 0
	e.writeFile = func(name string, data []byte, perm os.FileMode) error {
		writes++
		return os.WriteFile(name, data, perm)
	}
	apply(t, e, hookOp(path, "Read", "old.mjs"))
	old := records(t, e)[0]
	writes = 0

	op := hookOp(path, "Read", "new.mjs")
	planned := mustPlan(t, e, op, old)
	if planned.Action != ActionUpdate {
		t.Fatalf("plan = %+v", planned)
	}
	rec, err := e.ApplyOp(planned, old, nil)
	if err != nil {
		t.Fatal(err)
	}
	if writes != 1 {
		t.Errorf("writes = %d, want 1", writes)
	}
	got := read(t, path)
	if strings.Contains(got, "old.mjs") || !strings.Contains(got, "new.mjs") {
		t.Errorf("settings = %s", got)
	}
	if rec.Command == nil || *rec.Command != "new.mjs" {
		t.Errorf("command = %v", rec.Command)
	}
	if rec.HookCreated == nil || *rec.HookCreated != manifest.HookCreatedHooks {
		t.Errorf("hookCreated = %v", rec.HookCreated)
	}
	if rec.CreatedFile == nil || !*rec.CreatedFile {
		t.Errorf("createdFile = %v", rec.CreatedFile)
	}
	if len(rec.CreatedDirs) != len(old.CreatedDirs) || len(rec.CreatedDirs) == 0 {
		t.Errorf("createdDirs = %v, old %v", rec.CreatedDirs, old.CreatedDirs)
	}
	// The new record still undoes everything the first install created.
	if res, err := e.UndoRecord(rec, false); err != nil || res.Outcome != UndoRemoved {
		t.Fatalf("undo = %+v %v", res, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("created settings.json kept")
	}
}

func TestJSONHookSwapEntryIntoNewGroup(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	put(t, path, "{\"hooks\":{\"PreToolUse\":[{\"matcher\":\"Read\",\"hooks\":[{\"type\":\"command\",\"command\":\"mine\"}]}]}}\n")
	apply(t, e, hookOp(path, "Read", "old.mjs"))
	old := records(t, e)[0]
	if old.HookCreated == nil || *old.HookCreated != manifest.HookCreatedEntry {
		t.Fatalf("old = %v", old.HookCreated)
	}
	op := hookOp(path, "Write", "new.mjs")
	rec, err := e.ApplyOp(mustPlan(t, e, op, old), old, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec.HookCreated == nil || *rec.HookCreated != manifest.HookCreatedGroup {
		t.Errorf("hookCreated = %v", rec.HookCreated)
	}
	if got := read(t, path); strings.Contains(got, "old.mjs") || !strings.Contains(got, "new.mjs") || !strings.Contains(got, "mine") {
		t.Errorf("settings = %s", got)
	}
}

func TestJSONHookSwapFailedWriteKeepsOldHook(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	apply(t, e, hookOp(path, "Read", "old.mjs"))
	old := records(t, e)[0]
	before := read(t, path)
	e.writeFile = func(string, []byte, os.FileMode) error { return errors.New("ENOSPC: no space left on device") }
	op := hookOp(path, "Read", "new.mjs")
	if _, err := e.ApplyOp(mustPlan(t, e, op, old), old, nil); err == nil {
		t.Fatal("want error")
	}
	if got := read(t, path); got != before || !strings.Contains(got, "old.mjs") {
		t.Errorf("settings = %s", got)
	}
}
