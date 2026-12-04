package ops

import (
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
)

func init() { handlers[manifest.KindJSONHook] = jsonHookHandler{} }

// jsonHookHandler handles ops that add one command hook to a settings file.
type jsonHookHandler struct{}

func (jsonHookHandler) plan(_ *Engine, op manifest.Op, current *string, _ *manifest.Record) (Planned, error) {
	if current == nil {
		return Planned{Op: op, Action: ActionCreate}, nil
	}
	root, err := jsonc.ParseJSON(op.Path, *current)
	if err != nil {
		return Planned{}, err
	}
	has, err := hasHookStrict(root, op.Event, op.Matcher, op.Command, op.Args)
	if err != nil {
		return Planned{}, err
	}
	if has {
		if op.Args != nil {
			_, _, h, err := findHookEntry(root, op.Event, op.Matcher, op.Command, op.Args)
			if err != nil {
				return Planned{}, err
			}
			if h != nil && onFailureOf(h) != op.OnFailure {
				return Planned{Op: op, Action: ActionUpdate, Reason: "onFailure differs from \"" + op.OnFailure + "\""}, nil
			}
		}
		return Planned{Op: op, Action: ActionUnchanged}, nil
	}
	return Planned{Op: op, Action: ActionUpdate}, nil
}

// hookChanged reports whether the op's hook identity (command and args) differs from the
// record's.
func hookChanged(r *manifest.Record, op manifest.Op) bool {
	return manifest.HookIdentity(*r.Command, r.Args) != manifest.HookIdentity(op.Command, op.Args)
}

// swapHook adds the new hook and then removes the old one from the result, so the caller
// writes both in one go. This is an intentional difference from TypeScript (decision
// 2026-12-03, ticket RIG-21): adding the new entry before removing the old in one write means
// a failure cannot lose the hook.
func swapHook(text string, op manifest.Op, old *manifest.Record) (string, manifest.HookCreated, error) {
	added, created, err := addHook(text, op.Event, op.Matcher, op.Command, op.Args, op.OnFailure)
	if err != nil {
		return "", "", err
	}
	oldCreated := manifest.HookCreatedGroup
	if old.HookCreated != nil {
		oldCreated = *old.HookCreated
	}
	event, command := "", ""
	if old.Event != nil {
		event = *old.Event
	}
	if old.Command != nil {
		command = *old.Command
	}
	out, err := removeHook(added, event, command, old.Args, oldCreated)
	if err != nil {
		return "", "", err
	}
	// The new entry inherits what the old one created, except when the old hook is no longer
	// in the file (its containers may be the user's now) and when an entry the old one joined
	// cannot stand for a group the new one had to add: uninstall would leave it empty.
	if old.HookCreated == nil || out == added ||
		(oldCreated == manifest.HookCreatedEntry && created == manifest.HookCreatedGroup) {
		return out, created, nil
	}
	return out, oldCreated, nil
}

func (jsonHookHandler) write(e *Engine, w *writeCtx) (*manifest.Record, error) {
	op := w.planned.Op
	var hookCreated *manifest.HookCreated
	if w.existing != nil {
		hookCreated = w.existing.HookCreated
	}
	if w.planned.Action != ActionUnchanged {
		text := "{}\n"
		if w.current != nil {
			text = *w.current
		}
		var next string
		var created manifest.HookCreated
		var err error
		swapping := w.existing != nil && w.existing.Command != nil && hookChanged(w.existing, op)
		fixed := false
		if op.Args != nil && w.current != nil && !swapping {
			// The entry is there with another onFailure: fix it in place, add nothing.
			next, fixed, err = setHookOnFailure(text, op)
			if err != nil {
				return nil, err
			}
		}
		if fixed {
			created = ""
		} else if swapping && w.current != nil {
			next, created, err = swapHook(text, op, w.existing)
		} else {
			next, created, err = addHook(text, op.Event, op.Matcher, op.Command, op.Args, op.OnFailure)
		}
		if err != nil {
			return nil, err
		}
		if err := e.writeAtomic(op.Path, next, false); err != nil {
			return nil, err
		}
		if !fixed && (hookCreated == nil || swapping) {
			hookCreated = &created
		}
	}
	rec := w.base
	rec.Event = strPtr(op.Event)
	rec.Command = strPtr(op.Command)
	rec.Args = op.Args
	rec.CreatedFile = boolPtr(w.createdFile)
	rec.HookCreated = hookCreated
	if w.existing != nil && w.existing.Prev != nil && w.existing.Command != nil && hookChanged(w.existing, op) {
		rec.Prev = w.existing.Prev
	}
	rec.SetOrder(w.orderWith("event", "command", "args", "createdFile", "hookCreated")...)
	return rec, nil
}

func (jsonHookHandler) undo(e *Engine, r *manifest.Record, current string, _ bool) (UndoResult, error) {
	event, command := "", ""
	if r.Event != nil {
		event = *r.Event
	}
	if r.Command != nil {
		command = *r.Command
	}
	created := manifest.HookCreatedGroup
	if r.HookCreated != nil {
		created = *r.HookCreated
	}
	next, err := removeHook(current, event, command, r.Args, created)
	if err != nil {
		return UndoResult{}, err
	}
	if next == current {
		return UndoResult{Record: r, Outcome: UndoAlreadyGone}, nil
	}
	if err := writeOrDropJSON(e, r, next); err != nil {
		return UndoResult{}, err
	}
	return UndoResult{Record: r, Outcome: UndoRemoved}, nil
}

func (jsonHookHandler) state(_ *Engine, r *manifest.Record, current string) (RecordState, error) {
	root, err := jsonc.ParseJSON(r.Path, current)
	if err != nil {
		return "", err
	}
	event, command := "", ""
	if r.Event != nil {
		event = *r.Event
	}
	if r.Command != nil {
		command = *r.Command
	}
	// groups.some((g) => (g.hooks ?? []).some((h) => h.command === r.command)), throwing where
	// it throws.
	for _, g := range hookGroups(root, event) {
		hooks, err := groupHooksStrict(g)
		if err != nil {
			return "", err
		}
		i, err := hookIndexStrict(hooks, command, r.Args)
		if err != nil {
			return "", err
		}
		if i >= 0 {
			return StateOK, nil
		}
	}
	return StateMissing, nil
}
