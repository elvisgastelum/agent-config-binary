package ops

import (
	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
)

func init() { handlers[manifest.KindJSONSet] = jsonSetHandler{} }

// jsonSetHandler handles ops that set one value at a pointer in a JSON or JSONC file.
type jsonSetHandler struct{}

// existingPrefix counts the leading pointer segments already present, never the last one.
func existingPrefix(root *jsonc.Value, pointer []string) int {
	depth := 0
	for depth < len(pointer)-1 {
		if _, ok := jsonc.GetAt(root, pointer[:depth+1]); !ok {
			break
		}
		depth++
	}
	return depth
}

func (jsonSetHandler) plan(_ *Engine, op manifest.Op, current *string, _ *manifest.Record) (Planned, error) {
	if current == nil {
		if op.RequireParent {
			return Planned{Op: op, Action: ActionSkip, Reason: "not installed"}, nil
		}
		return Planned{Op: op, Action: ActionCreate}, nil
	}
	root, err := jsonc.ParseJSON(op.Path, *current)
	if err != nil {
		return Planned{}, err
	}
	if op.RequireParent && len(op.Pointer) > 0 {
		if _, ok := jsonc.GetAt(root, op.Pointer[:len(op.Pointer)-1]); !ok {
			return Planned{Op: op, Action: ActionSkip, Reason: "not installed"}, nil
		}
	}
	got, present := jsonc.GetAt(root, op.Pointer)
	if present && op.Value != nil && jsonc.DeepEqual(got, op.Value) {
		return Planned{Op: op, Action: ActionUnchanged}, nil
	}
	if present {
		return Planned{Op: op, Action: ActionUpdate}, nil
	}
	return Planned{Op: op, Action: ActionCreate}, nil
}

func (jsonSetHandler) write(e *Engine, w *writeCtx) (*manifest.Record, error) {
	op := w.planned.Op
	text := "{}\n"
	if w.current != nil {
		text = *w.current
	}
	root, err := jsonc.ParseJSON(op.Path, text)
	if err != nil {
		return nil, err
	}
	var prev *manifest.Prev
	if w.existing != nil && w.existing.Prev != nil {
		prev = w.existing.Prev
	} else {
		got, present := jsonc.GetAt(root, op.Pointer)
		prev = &manifest.Prev{Present: present}
		if present {
			prev.Value = got
		}
	}
	var depth int
	if w.existing != nil && w.existing.ExistingDepth != nil {
		depth = *w.existing.ExistingDepth
	} else {
		depth = existingPrefix(root, op.Pointer)
	}
	if w.planned.Action != ActionUnchanged {
		next, err := jsonc.SetJSON(text, pathAny(op.Pointer), op.Value)
		if err != nil {
			return nil, err
		}
		if err := e.writeAtomic(op.Path, next, false); err != nil {
			return nil, err
		}
	}
	rec := w.base
	rec.Pointer = op.Pointer
	rec.Value = op.Value
	rec.Prev = prev
	rec.ExistingDepth = &depth
	rec.CreatedFile = boolPtr(w.createdFile)
	rec.SetOrder(w.orderWith("pointer", "value", "prev", "existingDepth", "createdFile")...)
	return rec, nil
}

func (jsonSetHandler) undo(e *Engine, r *manifest.Record, current string, force bool) (UndoResult, error) {
	root, err := jsonc.ParseJSON(r.Path, current)
	if err != nil {
		return UndoResult{}, err
	}
	got, present := jsonc.GetAt(root, r.Pointer)
	if (!present || !jsonc.DeepEqual(got, r.Value)) && !force {
		return UndoResult{Record: r, Outcome: UndoKeptModified, Note: "value changed since install; left as is"}, nil
	}
	restored := r.Prev != nil && r.Prev.Present
	var back *jsonc.Value
	if restored {
		back = r.Prev.Value // a nil value removes the key, as undefined does in TypeScript
	}
	next, err := jsonc.SetJSON(current, pathAny(r.Pointer), back)
	if err != nil {
		return UndoResult{}, err
	}
	if !restored {
		keep := len(r.Pointer) - 1
		if r.ExistingDepth != nil {
			keep = *r.ExistingDepth
		}
		if next, err = jsonc.PruneParents(next, r.Pointer, keep); err != nil {
			return UndoResult{}, err
		}
	}
	if err := writeOrDropJSON(e, r, next); err != nil {
		return UndoResult{}, err
	}
	if restored {
		return UndoResult{Record: r, Outcome: UndoRestored}, nil
	}
	return UndoResult{Record: r, Outcome: UndoRemoved}, nil
}

func (jsonSetHandler) state(_ *Engine, r *manifest.Record, current string) (RecordState, error) {
	root, err := jsonc.ParseJSON(r.Path, current)
	if err != nil {
		return "", err
	}
	if got, ok := jsonc.GetAt(root, r.Pointer); ok && jsonc.DeepEqual(got, r.Value) {
		return StateOK, nil
	}
	return StateDrifted, nil
}
