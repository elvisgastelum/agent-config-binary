package ops

import (
	"strings"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/textedit"
)

func init() { handlers[manifest.KindFrontmatter] = frontmatterHandler{} }

// frontmatterHandler handles ops that set one key in a file's frontmatter. It never reads
// Op.RequireFile: a missing file is always skipped.
type frontmatterHandler struct{}

// hasFrontmatter reports an opening fence on the first line and a closing one after it.
func hasFrontmatter(text string) bool {
	lines := strings.Split(text, "\n")
	if lines[0] != "---" {
		return false
	}
	for _, l := range lines[1:] {
		if l == "---" {
			return true
		}
	}
	return false
}

// isString reports whether v is the string s.
func isString(v *jsonc.Value, s string) bool {
	return v != nil && v.Kind == jsonc.String && v.Str == s
}

func (frontmatterHandler) plan(_ *Engine, op manifest.Op, current *string, _ *manifest.Record) (Planned, error) {
	if current == nil {
		return Planned{Op: op, Action: ActionSkip, Reason: "not installed"}, nil
	}
	if !hasFrontmatter(*current) {
		return Planned{Op: op, Action: ActionSkip, Reason: "no frontmatter"}, nil
	}
	got := textedit.GetFrontmatter(*current, op.Key)
	if got.Present && got.Value == op.FrontmatterValue {
		return Planned{Op: op, Action: ActionUnchanged}, nil
	}
	return Planned{Op: op, Action: ActionUpdate}, nil
}

func (frontmatterHandler) write(e *Engine, w *writeCtx) (*manifest.Record, error) {
	op := w.planned.Op
	text := ""
	if w.current != nil {
		text = *w.current
	}
	got := textedit.GetFrontmatter(text, op.Key)
	var prev *manifest.Prev
	if w.existing != nil && w.existing.Prev != nil {
		prev = w.existing.Prev
	} else {
		prev = &manifest.Prev{Present: got.Present}
		if got.Present {
			prev.Value = jsonc.NewString(got.Raw)
		}
	}
	if w.planned.Action != ActionUnchanged {
		next, err := textedit.SetFrontmatter(text, op.Key, &op.FrontmatterValue)
		if err != nil {
			return nil, err
		}
		if err := e.writeAtomic(op.Path, next, false); err != nil {
			return nil, err
		}
	}
	rec := w.base
	rec.Key = strPtr(op.Key)
	rec.Value = jsonc.NewString(op.FrontmatterValue)
	rec.Prev = prev
	rec.SetOrder(w.orderWith("key", "value", "prev")...)
	return rec, nil
}

func (frontmatterHandler) undo(e *Engine, r *manifest.Record, current string, force bool) (UndoResult, error) {
	key := ""
	if r.Key != nil {
		key = *r.Key
	}
	got := textedit.GetFrontmatter(current, key)
	if (!got.Present || !isString(r.Value, got.Value)) && !force {
		return UndoResult{Record: r, Outcome: UndoKeptModified, Note: "value changed since install (gentle-ai sync?); left as is"}, nil
	}
	var prev *string // raw text as found
	restored := r.Prev != nil && r.Prev.Present
	if restored {
		s := "undefined"
		if v := r.Prev.Value; v != nil {
			if v.Kind == jsonc.String {
				s = v.Str
			} else {
				s = jsonc.Marshal(v)
			}
		}
		prev = &s
	}
	next, err := textedit.SetFrontmatter(current, key, prev)
	if err != nil {
		return UndoResult{}, err
	}
	if err := e.writeAtomic(r.Path, next, false); err != nil {
		return UndoResult{}, err
	}
	if restored {
		return UndoResult{Record: r, Outcome: UndoRestored}, nil
	}
	return UndoResult{Record: r, Outcome: UndoRemoved}, nil
}

func (frontmatterHandler) state(_ *Engine, r *manifest.Record, current string) (RecordState, error) {
	key := ""
	if r.Key != nil {
		key = *r.Key
	}
	got := textedit.GetFrontmatter(current, key)
	if got.Present && isString(r.Value, got.Value) {
		return StateOK, nil
	}
	return StateDrifted, nil
}
