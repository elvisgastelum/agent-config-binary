package ops

import (
	"errors"
	"io/fs"
	"os"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
)

// pathAny converts a pointer to the path form jsonc's edit functions take.
func pathAny(pointer []string, more ...any) []any {
	out := make([]any, 0, len(pointer)+len(more))
	for _, s := range pointer {
		out = append(out, s)
	}
	return append(out, more...)
}

// isEmptyContainer reports an object or array with nothing in it.
func isEmptyContainer(v *jsonc.Value) bool {
	return v != nil && ((v.Kind == jsonc.Object && len(v.Members) == 0) || (v.Kind == jsonc.Array && len(v.Items) == 0))
}

// writeOrDropJSON deletes a JSON file agent-config created once nothing but `{}` is left in it.
func writeOrDropJSON(e *Engine, r *manifest.Record, text string) error {
	root, err := jsonc.ParseJSON(r.Path, text)
	if err != nil {
		return err
	}
	if r.CreatedFile != nil && *r.CreatedFile && isEmptyContainer(root) {
		if err := os.Remove(r.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return e.writeAtomic(r.Path, text, false)
}

// ---------------------------------------------------------------- hooks helpers

// hookGroups is the array at hooks.<event>, or nil when it is absent or not an array.
func hookGroups(root *jsonc.Value, event string) []*jsonc.Value {
	got, ok := jsonc.GetAt(root, []string{"hooks", event})
	if ok && got.Kind == jsonc.Array {
		return got.Items
	}
	return nil
}

// groupHooks is the hooks array of a group; nil when the group is no object or has none.
func groupHooks(g *jsonc.Value) ([]*jsonc.Value, bool) {
	h, ok := g.Get("hooks")
	if !ok || h.Kind != jsonc.Array {
		return nil, false
	}
	return h.Items, true
}

func groupMatches(g *jsonc.Value, matcher string) bool {
	m, ok := g.Get("matcher")
	return ok && m.Kind == jsonc.String && m.Str == matcher
}

// The strict helpers below mirror how src/ops.ts reads a settings file it does not control: a
// null group or hook entry makes the property read throw, and a `hooks` that is no array makes
// `.some` throw. Reading a property of any other primitive gives undefined, so it never throws.

// nullRead is the TypeError V8 raises for reading prop of null.
func nullRead(prop string) error {
	return errors.New("Cannot read properties of null (reading '" + prop + "')") //nolint:staticcheck // ST1005: message matches V8 byte for byte
}

// errHooksNotArray is the TypeError for `(g.hooks ?? []).some` when hooks is no array.
func errHooksNotArray() error {
	return errors.New("(g.hooks ?? []).some is not a function") //nolint:staticcheck // ST1005: message matches V8 byte for byte
}

// groupMatchesStrict is `g.matcher === matcher`, which throws for a null group.
func groupMatchesStrict(g *jsonc.Value, matcher string) (bool, error) {
	if g.Kind == jsonc.Null {
		return false, nullRead("matcher")
	}
	return groupMatches(g, matcher), nil
}

// groupHooksStrict is `g.hooks ?? []` followed by `.some`: a null group throws, an absent or
// null hooks is empty, and any hooks that is no array throws.
func groupHooksStrict(g *jsonc.Value) ([]*jsonc.Value, error) {
	if g.Kind == jsonc.Null {
		return nil, nullRead("hooks")
	}
	h, ok := g.Get("hooks")
	switch {
	case !ok || h.Kind == jsonc.Null:
		return nil, nil
	case h.Kind != jsonc.Array:
		return nil, errHooksNotArray()
	}
	return h.Items, nil
}

// hookIndexStrict is `hooks.findIndex((h) => h.command === command)`: a null entry reached
// before a match throws. With non-nil args an entry must also have an "args" array of
// strings equal to them; nil args match on the command alone.
func hookIndexStrict(hooks []*jsonc.Value, command string, args []string) (int, error) {
	for i, h := range hooks {
		if h.Kind == jsonc.Null {
			return -1, nullRead("command")
		}
		if c, ok := h.Get("command"); ok && c.Kind == jsonc.String && c.Str == command && argsMatch(h, args) {
			return i, nil
		}
	}
	return -1, nil
}

// argsMatch reports whether the entry's "args" equals want; nil want matches any entry.
func argsMatch(h *jsonc.Value, want []string) bool {
	if want == nil {
		return true
	}
	a, ok := h.Get("args")
	if !ok || a.Kind != jsonc.Array || len(a.Items) != len(want) {
		return false
	}
	for i, it := range a.Items {
		if it.Kind != jsonc.String || it.Str != want[i] {
			return false
		}
	}
	return true
}

// hasHookStrict is hasHook in src/ops.ts, throwing where it throws.
func hasHookStrict(root *jsonc.Value, event, matcher, command string, args []string) (bool, error) {
	for _, g := range hookGroups(root, event) {
		match, err := groupMatchesStrict(g, matcher)
		if err != nil {
			return false, err
		}
		if !match {
			continue
		}
		hooks, err := groupHooksStrict(g)
		if err != nil {
			return false, err
		}
		i, err := hookIndexStrict(hooks, command, args)
		if err != nil || i >= 0 {
			return i >= 0, err
		}
	}
	return false, nil
}

// findHookEntry locates the entry hasHookStrict finds: its group index, entry index and value.
func findHookEntry(root *jsonc.Value, event, matcher, command string, args []string) (int, int, *jsonc.Value, error) {
	for gi, g := range hookGroups(root, event) {
		match, err := groupMatchesStrict(g, matcher)
		if err != nil {
			return -1, -1, nil, err
		}
		if !match {
			continue
		}
		hooks, err := groupHooksStrict(g)
		if err != nil {
			return -1, -1, nil, err
		}
		i, err := hookIndexStrict(hooks, command, args)
		if err != nil || i >= 0 {
			if i < 0 {
				return -1, -1, nil, err
			}
			return gi, i, hooks[i], err
		}
	}
	return -1, -1, nil, nil
}

// onFailureOf is the entry's "onFailure" string; "" when it is missing or no string.
func onFailureOf(h *jsonc.Value) string {
	if v, ok := h.Get("onFailure"); ok && v.Kind == jsonc.String {
		return v.Str
	}
	return ""
}

// setHookOnFailure sets the matching entry's "onFailure" in place (removing it when
// onFailure is ""), touching nothing else. found is false when no entry matches.
func setHookOnFailure(text string, op manifest.Op) (out string, found bool, err error) {
	root, err := jsonc.ParseJSON("settings", text)
	if err != nil {
		return "", false, err
	}
	gi, hi, h, err := findHookEntry(root, op.Event, op.Matcher, op.Command, op.Args)
	if err != nil || h == nil {
		return text, false, err
	}
	if onFailureOf(h) == op.OnFailure {
		return text, true, nil
	}
	var v *jsonc.Value
	if op.OnFailure != "" {
		v = jsonc.NewString(op.OnFailure)
	}
	out, err = jsonc.SetJSON(text, []any{"hooks", op.Event, gi, "hooks", hi, "onFailure"}, v)
	return out, true, err
}

// addHook adds one hook entry in place, touching nothing else in the file.
func addHook(text, event, matcher, command string, args []string, onFailure string) (string, manifest.HookCreated, error) {
	root, err := jsonc.ParseJSON("settings", text)
	if err != nil {
		return "", "", err
	}
	members := []jsonc.Member{
		{Key: "type", Value: jsonc.NewString("command")},
		{Key: "command", Value: jsonc.NewString(command)},
	}
	if args != nil {
		items := make([]*jsonc.Value, len(args))
		for i, a := range args {
			items[i] = jsonc.NewString(a)
		}
		members = append(members, jsonc.Member{Key: "args", Value: jsonc.NewArray(items...)})
	}
	if onFailure != "" {
		members = append(members, jsonc.Member{Key: "onFailure", Value: jsonc.NewString(onFailure)})
	}
	entry := jsonc.NewObject(members...)
	group := jsonc.NewObject(
		jsonc.Member{Key: "matcher", Value: jsonc.NewString(matcher)},
		jsonc.Member{Key: "hooks", Value: jsonc.NewArray(entry)},
	)
	if _, ok := jsonc.GetAt(root, []string{"hooks"}); !ok {
		out, err := jsonc.SetJSON(text, []any{"hooks"}, jsonc.NewObject(jsonc.Member{Key: event, Value: jsonc.NewArray(group)}))
		return out, manifest.HookCreatedHooks, err
	}
	if _, ok := jsonc.GetAt(root, []string{"hooks", event}); !ok {
		out, err := jsonc.SetJSON(text, []any{"hooks", event}, jsonc.NewArray(group))
		return out, manifest.HookCreatedEvent, err
	}
	idx := -1
	for i, g := range hookGroups(root, event) {
		match, err := groupMatchesStrict(g, matcher)
		if err != nil {
			return "", "", err
		}
		if _, isArr := groupHooks(g); match && isArr {
			idx = i
			break
		}
	}
	if idx < 0 {
		out, err := jsonc.AppendToArray(text, []any{"hooks", event}, group)
		return out, manifest.HookCreatedGroup, err
	}
	out, err := jsonc.AppendToArray(text, []any{"hooks", event, idx, "hooks"}, entry)
	return out, manifest.HookCreatedEntry, err
}

// removeHook removes the hook entry and only the containers agent-config created for it.
func removeHook(text, event, command string, args []string, created manifest.HookCreated) (string, error) {
	root, err := jsonc.ParseJSON("settings", text)
	if err != nil {
		return "", err
	}
	groups := hookGroups(root, event)
	gi, hi := -1, -1
	var hooks []*jsonc.Value
	for i, g := range groups {
		hs, err := groupHooksStrict(g)
		if err != nil {
			return "", err
		}
		j, err := hookIndexStrict(hs, command, args)
		if err != nil {
			return "", err
		}
		if j >= 0 {
			gi, hi, hooks = i, j, hs
			break
		}
	}
	if gi < 0 {
		return text, nil
	}
	var out string
	if created != manifest.HookCreatedEntry && len(hooks) == 1 {
		out = jsonc.RemoveFromArray(text, []any{"hooks", event}, gi)
	} else {
		out = jsonc.RemoveFromArray(text, []any{"hooks", event, gi, "hooks"}, hi)
	}
	isEmpty := func(pointer []string) (bool, error) {
		r, err := jsonc.ParseJSON("settings", out)
		if err != nil {
			return false, err
		}
		got, ok := jsonc.GetAt(r, pointer)
		return ok && isEmptyContainer(got), nil
	}
	if created == manifest.HookCreatedEvent || created == manifest.HookCreatedHooks {
		empty, err := isEmpty([]string{"hooks", event})
		if err != nil {
			return "", err
		}
		if empty {
			if out, err = jsonc.SetJSON(out, []any{"hooks", event}, nil); err != nil {
				return "", err
			}
		}
	}
	if created == manifest.HookCreatedHooks {
		empty, err := isEmpty([]string{"hooks"})
		if err != nil {
			return "", err
		}
		if empty {
			if out, err = jsonc.SetJSON(out, []any{"hooks"}, nil); err != nil {
				return "", err
			}
		}
	}
	return out, nil
}
