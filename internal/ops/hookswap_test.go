package ops

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
)

// itemHook is hookOp for the commit item: buildPlan only marks a record stale for an item
// it plans.
func itemHook(path, matcher, command string) manifest.Op {
	op := hookOp(path, matcher, command)
	op.Item = "commit@user"
	return op
}

// swapPlan installs old.mjs, then plans the stale removal of its record followed by the op
// for new.mjs, as buildPlan in src/commands.ts orders them.
func swapPlan(t *testing.T, e *Engine, path string) (*manifest.Record, []Planned) {
	t.Helper()
	apply(t, e, itemHook(path, "Read", "old.mjs"))
	old := records(t, e)[0]
	return old, []Planned{PlanRemoval(old), mustPlan(t, e, itemHook(path, "Read", "new.mjs"), nil)}
}

func TestApplyPlanSwapsHookCommandInOneWrite(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	old, plan := swapPlan(t, e, path)
	writes := 0
	e.writeFile = func(name string, data []byte, perm os.FileMode) error {
		writes++
		return os.WriteFile(name, data, perm)
	}
	res, err := e.ApplyPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 || len(res.Applied) != 2 {
		t.Fatalf("result = %+v", res)
	}
	// The manifest is saved by internal/manifest, so this counts settings.json writes only.
	if writes != 1 {
		t.Errorf("writes = %d, want 1", writes)
	}
	if got := read(t, path); strings.Contains(got, "old.mjs") || !strings.Contains(got, "new.mjs") {
		t.Errorf("settings = %s", got)
	}
	recs := records(t, e)
	if len(recs) != 1 || recs[0].Command == nil || *recs[0].Command != "new.mjs" {
		t.Fatalf("records = %+v", recs)
	}
	rec := recs[0]
	if rec.HookCreated == nil || *rec.HookCreated != *old.HookCreated {
		t.Errorf("hookCreated = %v, want %v", rec.HookCreated, *old.HookCreated)
	}
	if rec.CreatedFile == nil || !*rec.CreatedFile {
		t.Errorf("createdFile = %v", rec.CreatedFile)
	}
	if strings.Join(rec.CreatedDirs, ",") != strings.Join(old.CreatedDirs, ",") {
		t.Errorf("createdDirs = %v, want %v", rec.CreatedDirs, old.CreatedDirs)
	}
	// Uninstall still removes everything the first install created.
	uninstallAll(t, e, false)
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("created .claude kept: %v", err)
	}
}

// A failure between adding the new hook and removing the old one cannot lose the hook: both
// happen in one write, so a failed write leaves the old hook and its record as they were.
func TestApplyPlanSwapFailureKeepsOldHook(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	old, plan := swapPlan(t, e, path)
	before := read(t, path)
	e.writeFile = func(name string, data []byte, perm os.FileMode) error {
		if strings.HasPrefix(filepath.Base(name), "settings.json") {
			return errors.New("ENOSPC: no space left on device")
		}
		return os.WriteFile(name, data, perm)
	}
	res, err := e.ApplyPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 1 || len(res.Applied) != 0 {
		t.Fatalf("result = %+v", res)
	}
	if got := read(t, path); got != before || !strings.Contains(got, "old.mjs") {
		t.Errorf("settings = %s", got)
	}
	recs := records(t, e)
	if len(recs) != 1 || manifest.RecordKey(recs[0]) != manifest.RecordKey(old) {
		t.Fatalf("records = %+v", recs)
	}
}

// A settings file the user deleted has no hook to keep, so the pair applies as TypeScript
// does: the removal, then a fresh create.
func TestApplyPlanSwapMissingFileFallsBack(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, ".claude", "settings.json")
	_, plan := swapPlan(t, e, path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	res, err := e.ApplyPlan(plan)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Errors) != 0 || len(res.Applied) != 2 {
		t.Fatalf("result = %+v", res)
	}
	if got := read(t, path); !strings.Contains(got, "new.mjs") {
		t.Errorf("settings = %s", got)
	}
	recs := records(t, e)
	if len(recs) != 1 || *recs[0].Command != "new.mjs" || !*recs[0].CreatedFile ||
		*recs[0].HookCreated != manifest.HookCreatedHooks {
		t.Fatalf("records = %+v", recs)
	}
}

// A new command already in the file plans as unchanged, so there is nothing to swap: the old
// hook is removed as TypeScript does.
func TestApplyPlanSwapSkipsUnchangedOp(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	put(t, path, "{\"hooks\":{\"PreToolUse\":[{\"matcher\":\"Read\",\"hooks\":[{\"type\":\"command\",\"command\":\"new.mjs\"}]}]}}\n")
	apply(t, e, itemHook(path, "Read", "old.mjs"))
	old := records(t, e)[0]
	plan := []Planned{PlanRemoval(old), mustPlan(t, e, itemHook(path, "Read", "new.mjs"), nil)}
	if plan[1].Action != ActionUnchanged {
		t.Fatalf("plan = %+v", plan[1])
	}
	if swaps := hookSwaps(plan, newRecordSet(nil)); len(swaps) != 0 {
		t.Fatalf("swaps = %v", swaps)
	}
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); strings.Contains(got, "old.mjs") || !strings.Contains(got, "new.mjs") {
		t.Errorf("settings = %s", got)
	}
}

// swapAfterEdit installs old.mjs into the file as it is now, lets the user rewrite the file to
// edited, then plans the swap to new.mjs.
func swapAfterEdit(t *testing.T, e *Engine, path, edited string) []Planned {
	t.Helper()
	apply(t, e, itemHook(path, "Read", "old.mjs"))
	old := records(t, e)[0]
	put(t, path, edited)
	return []Planned{PlanRemoval(old), mustPlan(t, e, itemHook(path, "Read", "new.mjs"), nil)}
}

func decodeJSON(t *testing.T, text string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		t.Fatalf("%v in %q", err, text)
	}
	return v
}

// The old hook joined a user group (hookCreated entry) and the user then deleted "hooks": the
// swap adds the new hook under a fresh "hooks", which is what uninstall must remove again,
// leaving nothing of the old record's entry marker behind.
func TestApplyPlanSwapOldGoneAfterUserDeletedHooksKey(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	put(t, path, `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[{"type":"command","command":"other"}]}]}}`+"\n")
	plan := swapAfterEdit(t, e, path, "{\"x\":1}\n")
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	recs := records(t, e)
	if len(recs) != 1 || *recs[0].Command != "new.mjs" || *recs[0].HookCreated != manifest.HookCreatedHooks {
		t.Fatalf("records = %+v", recs)
	}
	uninstallAll(t, e, false)
	if got, want := decodeJSON(t, read(t, path)), decodeJSON(t, `{"x":1}`); !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %s", read(t, path))
	}
}

// The old hook created its group and the user replaced that group with their own: the new
// hook joins the user's group, so it is recorded as an entry and uninstall keeps the group.
func TestApplyPlanSwapOldGroupReplacedByUserGroup(t *testing.T) {
	e, home := newEngine(t)
	path := filepath.Join(home, "s.json")
	put(t, path, "{\"hooks\":{\"PreToolUse\":[]}}\n")
	plan := swapAfterEdit(t, e, path, `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[],"mine":true}]}}`+"\n")
	if _, err := e.ApplyPlan(plan); err != nil {
		t.Fatal(err)
	}
	recs := records(t, e)
	if len(recs) != 1 || *recs[0].Command != "new.mjs" || *recs[0].HookCreated != manifest.HookCreatedEntry {
		t.Fatalf("records = %+v", recs)
	}
	uninstallAll(t, e, false)
	want := decodeJSON(t, `{"hooks":{"PreToolUse":[{"matcher":"Read","hooks":[],"mine":true}]}}`)
	if got := decodeJSON(t, read(t, path)); !reflect.DeepEqual(got, want) {
		t.Errorf("settings = %s", read(t, path))
	}
}

// A null group, a null hook entry or a hooks that is no array makes src/ops.ts throw a
// TypeError in hasHook (plan), addHook (apply) and removeHook (undo); each message is what V8
// prints. Other primitives read as undefined and never throw.
func TestHookHelpersThrowLikeTypeScript(t *testing.T) {
	const (
		nullMatcher = "Cannot read properties of null (reading 'matcher')"
		nullHooks   = "Cannot read properties of null (reading 'hooks')"
		nullCommand = "Cannot read properties of null (reading 'command')"
		notFunc     = "(g.hooks ?? []).some is not a function"
	)
	file := func(groups string) string { return `{"hooks":{"PreToolUse":[` + groups + `]}}` }
	good := `{"matcher":"Read","hooks":[{"type":"command","command":"c"}]}`
	cases := []struct {
		name, groups         string
		has, add, remove     string // wanted error text, "" for none
		hasWant, removeFound bool
	}{
		{name: "null group", groups: `null,` + good, has: nullMatcher, add: nullMatcher, remove: nullHooks},
		{name: "null group after match", groups: good + `,null`, hasWant: true, removeFound: true},
		{name: "null entry", groups: `{"matcher":"Read","hooks":[null,{"command":"c"}]}`, has: nullCommand, remove: nullCommand},
		{name: "null entry after match", groups: `{"matcher":"Read","hooks":[{"command":"c"},null]}`, hasWant: true, removeFound: true},
		{name: "hooks string", groups: `{"matcher":"Read","hooks":"x"},` + good, has: notFunc, remove: notFunc},
		{name: "hooks number", groups: `{"matcher":"Read","hooks":5},` + good, has: notFunc, remove: notFunc},
		{name: "hooks object", groups: `{"matcher":"Read","hooks":{"command":"c"}},` + good, has: notFunc, remove: notFunc},
		{name: "hooks bool", groups: `{"matcher":"Read","hooks":true},` + good, has: notFunc, remove: notFunc},
		{name: "hooks string other matcher", groups: `{"matcher":"Bash","hooks":"x"},` + good, hasWant: true, remove: notFunc},
		{name: "group number", groups: `5,"s",true,` + good, hasWant: true, removeFound: true},
		{name: "hooks null", groups: `{"matcher":"Read","hooks":null},` + good, hasWant: true, removeFound: true},
	}
	text := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := file(tc.groups)
			root, err := jsonc.ParseJSON("s", src)
			if err != nil {
				t.Fatal(err)
			}
			has, err := hasHookStrict(root, "PreToolUse", "Read", "c", nil)
			if text(err) != tc.has || (err == nil && has != tc.hasWant) {
				t.Errorf("hasHook = %v, %v; want %v, %q", has, err, tc.hasWant, tc.has)
			}
			// addHook only throws on a null group, and only before a matching group.
			_, _, err = addHook(src, "PreToolUse", "Read", "new", nil, "")
			if text(err) != tc.add {
				t.Errorf("addHook error = %q, want %q", text(err), tc.add)
			}
			out, err := removeHook(src, "PreToolUse", "c", nil, manifest.HookCreatedGroup)
			if text(err) != tc.remove || (err == nil && (out != src) != tc.removeFound) {
				t.Errorf("removeHook = %q, %v; want found=%v, %q", out, err, tc.removeFound, tc.remove)
			}
		})
	}
}
