package ops

import (
	"errors"
	"io/fs"
	"os"

	"github.com/elvisgastelum/agent-config/internal/manifest"
)

func init() { handlers[manifest.KindFile] = fileHandler{} }

// fileHandler handles ops that write a whole file.
type fileHandler struct{}

func (fileHandler) plan(_ *Engine, op manifest.Op, current *string, recorded *manifest.Record) (Planned, error) {
	switch {
	case current == nil:
		return Planned{Op: op, Action: ActionCreate}, nil
	case *current == op.Content:
		return Planned{Op: op, Action: ActionUnchanged}, nil
	case recorded != nil && truthy(recorded.Sha) && Sha256(*current) != *recorded.Sha:
		return Planned{Op: op, Action: ActionUpdate, Reason: "edited since install; your copy will be backed up"}, nil
	}
	return Planned{Op: op, Action: ActionUpdate}, nil
}

func (fileHandler) write(e *Engine, w *writeCtx) (*manifest.Record, error) {
	op, existing, current := w.planned.Op, w.existing, w.current
	var backup *string
	if existing != nil {
		backup = existing.Backup
	}
	// Back up a file agent-config did not write the first time it takes it over, even when
	// identical, so uninstall gives it back instead of deleting it.
	if current != nil && existing == nil {
		b, err := e.backupFile(op.Path)
		if err != nil {
			return nil, err
		}
		backup = &b
	}
	// A ladder file the user edited after install: keep their copy before overwriting it.
	if current != nil && existing != nil && truthy(existing.Sha) &&
		Sha256(*current) != *existing.Sha && *current != op.Content {
		b, err := e.backupFile(op.Path)
		if err != nil {
			return nil, err
		}
		w.note(op.Path + " was edited since install; your copy was saved to " + b)
	}
	if w.planned.Action != ActionUnchanged {
		if err := e.writeAtomic(op.Path, op.Content, op.Executable); err != nil {
			return nil, err
		}
	} else if op.Executable {
		if err := os.Chmod(op.Path, 0o755); err != nil {
			return nil, err
		}
	}
	rec := w.base
	rec.Sha = strPtr(Sha256(op.Content))
	if truthy(backup) {
		rec.Backup = backup
	}
	rec.SetOrder(w.orderWith("sha", "backup")...)
	return rec, nil
}

func (fileHandler) undo(e *Engine, r *manifest.Record, current string, force bool) (UndoResult, error) {
	if (r.Sha == nil || Sha256(current) != *r.Sha) && !force {
		return UndoResult{Record: r, Outcome: UndoKeptModified, Note: "changed since install; re-run with --force to remove"}, nil
	}
	if truthy(r.Backup) {
		backup := manifest.ResolveBackup(e.Paths, *r.Backup)
		if exists(backup) {
			data, err := os.ReadFile(backup)
			if err != nil {
				return UndoResult{}, err
			}
			if err := e.writeAtomic(r.Path, string(data), false); err != nil {
				return UndoResult{}, err
			}
			return UndoResult{Record: r, Outcome: UndoRestored, Note: "restored from " + backup}, nil
		}
	}
	if err := os.Remove(r.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return UndoResult{}, err
	}
	return UndoResult{Record: r, Outcome: UndoRemoved}, nil
}

func (fileHandler) state(_ *Engine, r *manifest.Record, current string) (RecordState, error) {
	if r.Sha != nil && Sha256(current) == *r.Sha {
		return StateOK, nil
	}
	return StateDrifted, nil
}
