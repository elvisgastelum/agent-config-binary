package ops

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/textedit"
)

func init() { handlers[manifest.KindBlock] = blockHandler{} }

// blockHandler handles ops that keep a managed block inside a file.
type blockHandler struct{}

func (blockHandler) plan(_ *Engine, op manifest.Op, current *string, _ *manifest.Record) (Planned, error) {
	if current == nil {
		return Planned{Op: op, Action: ActionCreate}, nil
	}
	markers := textedit.Markers(op.Markers)
	// A line the block would define twice (a TOML table the user already has) wins over it.
	if op.Conflict != "" && textedit.BlockConflict(*current, markers, op.Conflict) {
		return Planned{Op: op, Action: ActionSkip, Reason: "already configured (" + op.Conflict + ")"}, nil
	}
	if textedit.WithBlock(*current, op.Content, markers) == *current {
		return Planned{Op: op, Action: ActionUnchanged}, nil
	}
	return Planned{Op: op, Action: ActionUpdate}, nil
}

func (blockHandler) write(e *Engine, w *writeCtx) (*manifest.Record, error) {
	op, existing, current := w.planned.Op, w.existing, w.current
	if w.planned.Action != ActionUnchanged {
		text := ""
		if current != nil {
			text = *current
		}
		if err := e.writeAtomic(op.Path, textedit.WithBlock(text, op.Content, textedit.Markers(op.Markers)), false); err != nil {
			return nil, err
		}
	}
	var trailing bool
	switch {
	case existing != nil && existing.TrailingNewline != nil:
		trailing = *existing.TrailingNewline
	default:
		trailing = current == nil || *current == "" || strings.HasSuffix(*current, "\n")
	}
	rec := w.base
	rec.CreatedFile = boolPtr(w.createdFile)
	rec.TrailingNewline = boolPtr(trailing)
	if op.Markers != nil {
		rec.Markers = op.Markers
	}
	rec.SetOrder(w.orderWith("createdFile", "trailingNewline", "markers")...)
	return rec, nil
}

func (blockHandler) undo(e *Engine, r *manifest.Record, current string, _ bool) (UndoResult, error) {
	next := textedit.StripBlock(current, textedit.Markers(r.Markers))
	if next == current {
		return UndoResult{Record: r, Outcome: UndoAlreadyGone}, nil
	}
	if r.TrailingNewline != nil && !*r.TrailingNewline {
		next = strings.TrimSuffix(next, "\n")
	}
	if r.CreatedFile != nil && *r.CreatedFile && jsTrim(next) == "" {
		if err := os.Remove(r.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return UndoResult{}, err
		}
		return UndoResult{Record: r, Outcome: UndoRemoved}, nil
	}
	if err := e.writeAtomic(r.Path, next, false); err != nil {
		return UndoResult{}, err
	}
	return UndoResult{Record: r, Outcome: UndoRemoved}, nil
}

func (blockHandler) state(_ *Engine, r *manifest.Record, current string) (RecordState, error) {
	if textedit.HasBlock(current, textedit.Markers(r.Markers)) {
		return StateOK, nil
	}
	return StateMissing, nil
}
