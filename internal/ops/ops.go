package ops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/version"
)

// Engine plans and applies ops against the state in Paths.
type Engine struct {
	// Paths locates the manifest, the backups and the legacy state folder.
	Paths paths.Paths
	// Now stamps backups; nil means time.Now.
	Now func() time.Time
	// Version is stamped on applied records; "" means version.Version.
	Version string

	// writeFile writes the temp file of an atomic write; nil means os.WriteFile. Tests use it
	// to simulate a full disk.
	writeFile func(name string, data []byte, perm os.FileMode) error
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) version() string {
	if e.Version != "" {
		return e.Version
	}
	return version.Version
}

// Action says what applying a planned op does.
type Action string

// Planned actions.
const (
	ActionCreate    Action = "create"
	ActionUpdate    Action = "update"
	ActionUnchanged Action = "unchanged"
	ActionSkip      Action = "skip"
	ActionRemove    Action = "remove"
)

// Planned is an op with what applying it would do.
type Planned struct {
	Op     manifest.Op
	Action Action
	// Reason is empty when there is nothing to tell.
	Reason string
	// Record is, for a remove, the installed item to undo because the configuration no
	// longer produces it.
	Record *manifest.Record
}

// OpError is an op that failed to apply.
type OpError struct {
	Op  manifest.Op
	Err string
}

// ApplyResult is what ApplyPlan did.
type ApplyResult struct {
	Applied []Planned
	// Notes are things the user should know, such as where an edited file was backed up.
	Notes  []string
	Errors []OpError
}

// UndoOutcome is what undoing a record did.
type UndoOutcome string

// Undo outcomes.
const (
	UndoRemoved      UndoOutcome = "removed"
	UndoRestored     UndoOutcome = "restored"
	UndoKeptModified UndoOutcome = "kept-modified"
	UndoAlreadyGone  UndoOutcome = "already-gone"
)

// UndoResult is the outcome of undoing one record.
type UndoResult struct {
	Record  *manifest.Record
	Outcome UndoOutcome
	// Note is empty when there is nothing to tell.
	Note string
}

// RecordState compares a record with what is on disk.
type RecordState string

// Record states.
const (
	StateOK      RecordState = "ok"
	StateDrifted RecordState = "drifted"
	StateMissing RecordState = "missing"
)

// writeCtx carries what a kind handler needs to write one op.
type writeCtx struct {
	planned  Planned
	existing *manifest.Record
	notes    *[]string
	// base holds the fields every record shares; the handler completes and returns it.
	base *manifest.Record
	// current is the target's text, nil when absent.
	current *string
	// createdFile is true when the file did not exist before agent-config.
	createdFile bool
}

func (w *writeCtx) note(s string) { *w.notes = append(*w.notes, s) }

// kindHandler holds the behaviour that differs per op kind.
type kindHandler interface {
	// plan decides the action for op; current is the target's text, nil when absent.
	plan(e *Engine, op manifest.Op, current *string, recorded *manifest.Record) (Planned, error)
	// write applies a non-skip op and returns its record.
	write(e *Engine, w *writeCtx) (*manifest.Record, error)
	// undo reverts a record whose target exists, with current its text.
	undo(e *Engine, r *manifest.Record, current string, force bool) (UndoResult, error)
	// state compares a record with its existing target, with current its text.
	state(e *Engine, r *manifest.Record, current string) (RecordState, error)
}

// handlers maps each op kind to its handler; each kind's file registers itself.
var handlers = map[manifest.Kind]kindHandler{}

func handlerFor(kind manifest.Kind) (kindHandler, error) {
	h, ok := handlers[kind]
	if !ok {
		return nil, fmt.Errorf("unsupported op kind %q", string(kind))
	}
	return h, nil
}

// PlanRemoval plans undoing an installed item that the current configuration no longer
// produces.
func PlanRemoval(r *manifest.Record) Planned {
	op := manifest.Op{
		Kind:      r.Kind,
		Runtime:   r.Runtime,
		Component: r.Component,
		Path:      r.Path,
		Label:     r.Label,
	}
	if truthy(r.Item) {
		op.Item = *r.Item
	}
	return Planned{Op: op, Action: ActionRemove, Reason: "no longer part of the configuration", Record: r}
}

// ---------------------------------------------------------------- plan

// PlanOp decides what applying op does, given the record already kept for it (nil if none).
func (e *Engine) PlanOp(op manifest.Op, recorded *manifest.Record) (Planned, error) {
	planned, err := e.planTarget(op, recorded)
	if err != nil {
		return Planned{}, err
	}
	if broken := danglingLinks(op.Path); len(broken) > 0 &&
		(planned.Action == ActionCreate || planned.Action == ActionUpdate) && planned.Reason == "" {
		planned.Reason = "replaces a broken symlink at " + broken[0]
	}
	return planned, nil
}

func (e *Engine) planTarget(op manifest.Op, recorded *manifest.Record) (Planned, error) {
	h, err := handlerFor(op.Kind)
	if err != nil {
		return Planned{}, err
	}
	return h.plan(e, op, readPtr(op.Path), recorded)
}

// ---------------------------------------------------------------- apply

// backupFile copies path into the backups folder and returns where.
func (e *Engine) backupFile(path string) (string, error) {
	return manifest.BackupFile(e.Paths.StatePaths().Backups, path, e.now())
}

// ApplyOp applies one planned op and returns the manifest record to keep for it. Notes
// collects what the user should know; it may be nil.
func (e *Engine) ApplyOp(p Planned, existing *manifest.Record, notes *[]string) (*manifest.Record, error) {
	if p.Action == ActionSkip {
		return existing, nil
	}
	if notes == nil {
		notes = &[]string{}
	}
	// Replaced before anything else, so the missing directories below are real ones to create.
	fresh, err := replaceDanglingLinks(p.Op.Path)
	if err != nil {
		return nil, err
	}
	var links []manifest.ReplacedLink
	if existing != nil {
		links = append(links, existing.ReplacedLinks...)
	}
	links = append(links, fresh...)
	rec, err := e.writeTarget(p, existing, notes, links)
	if err != nil {
		// Nothing was recorded, so put the links back now or they would be lost: first clear
		// what this write left in their place (a temp file, folders up to the link), deepest
		// first.
		_ = os.Remove(p.Op.Path + ".agent-config-tmp")
		for _, link := range fresh {
			for d := filepath.Dir(p.Op.Path); underLink(d, link.Path); d = filepath.Dir(d) {
				if syscall.Rmdir(d) != nil {
					break // Not created by this write, or holds something else.
				}
			}
			// Occupied: the error returned below still reports the failed write. A link above
			// the target held a directory. On Windows a link that cannot be made (no symlink
			// privilege) is reported with the write, so it is not lost silently.
			if lerr := restoreLink(link.Target, link.Path, link.Path != p.Op.Path); lerr != nil && retryFailedLinks {
				err = errors.Join(err, fmt.Errorf("could not restore the symlink %s -> %s: %w", link.Path, link.Target, lerr))
			}
		}
		return nil, err
	}
	return rec, nil
}

// orderWith is the member order of a record in src/ops.ts writeTarget: the shared fields that
// were set, a kind's own members, then version. A field set later (replacedLinks handed to an
// heir) is not listed, so it saves after version as in TypeScript.
func (w *writeCtx) orderWith(own ...string) []string {
	out := []string{"kind", "runtime", "component", "path", "label"}
	if w.base.Item != nil {
		out = append(out, "item")
	}
	if len(w.base.ReplacedLinks) > 0 {
		out = append(out, "replacedLinks")
	}
	out = append(out, "createdDirs")
	out = append(out, own...)
	return append(out, "version")
}

func (e *Engine) writeTarget(p Planned, existing *manifest.Record, notes *[]string, links []manifest.ReplacedLink) (*manifest.Record, error) {
	h, err := handlerFor(p.Op.Kind)
	if err != nil {
		return nil, err
	}
	op := p.Op
	base := &manifest.Record{
		Kind:      op.Kind,
		Runtime:   op.Runtime,
		Component: op.Component,
		Path:      op.Path,
		Label:     op.Label,
	}
	if op.Item != "" {
		base.Item = strPtr(op.Item)
	}
	if len(links) > 0 {
		base.ReplacedLinks = links
	}
	current := readPtr(op.Path)
	if existing != nil && existing.CreatedDirs != nil {
		base.CreatedDirs = existing.CreatedDirs
	} else {
		base.CreatedDirs = missingDirs(filepath.Dir(op.Path))
	}
	createdFile := current == nil
	if existing != nil && existing.CreatedFile != nil {
		createdFile = *existing.CreatedFile
	}
	return h.write(e, &writeCtx{
		planned:     p,
		existing:    existing,
		notes:       notes,
		base:        base,
		current:     current,
		createdFile: createdFile,
	})
}

// recordSet is the manifest's records keyed by what they edit. Like a JavaScript Map it
// keeps insertion order, and setting a key again keeps its position.
type recordSet struct {
	keys  []string
	byKey map[string]*manifest.Record
}

func newRecordSet(records []*manifest.Record) *recordSet {
	s := &recordSet{byKey: map[string]*manifest.Record{}}
	for _, r := range records {
		s.set(manifest.RecordKey(r), r)
	}
	return s
}

func (s *recordSet) get(key string) *manifest.Record { return s.byKey[key] }

func (s *recordSet) set(key string, r *manifest.Record) {
	if _, ok := s.byKey[key]; !ok {
		s.keys = append(s.keys, key)
	}
	s.byKey[key] = r
}

func (s *recordSet) delete(key string) {
	if _, ok := s.byKey[key]; !ok {
		return
	}
	delete(s.byKey, key)
	for i, k := range s.keys {
		if k == key {
			s.keys = append(s.keys[:i], s.keys[i+1:]...)
			break
		}
	}
}

func (s *recordSet) values() []*manifest.Record {
	out := make([]*manifest.Record, 0, len(s.keys))
	for _, k := range s.keys {
		out = append(out, s.byKey[k])
	}
	return out
}

func (e *Engine) save(records []*manifest.Record) error {
	return manifest.Save(e.Paths.StatePaths().Manifest, &manifest.Manifest{Records: records})
}

// ApplyPlan applies each planned op in order and saves the manifest after every one, so a
// crash midway still leaves an accurate manifest. An op that fails is reported in the result;
// the error is only for a manifest that cannot be loaded or saved.
func (e *Engine) ApplyPlan(plan []Planned) (ApplyResult, error) {
	file := e.Paths.StatePaths().Manifest
	m, err := manifest.Load(file)
	if err != nil {
		return ApplyResult{}, err
	}
	set := newRecordSet(m.Records)
	result := ApplyResult{}
	swaps := hookSwaps(plan, set)
	deferred := map[int]bool{}
	for _, r := range swaps {
		deferred[r] = true
	}
	for i, planned := range plan {
		switch r, swap := swaps[i]; {
		case deferred[i]:
			continue // Applied together with the op that replaces it.
		case swap:
			e.applyHookSwap(plan[r], planned, set, &result)
		case planned.Action == ActionRemove && planned.Record != nil:
			e.applyRemoval(planned, set, &result)
		default:
			e.applyPlanned(planned, set, &result)
		}
		if err := e.save(set.values()); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (e *Engine) applyPlanned(planned Planned, set *recordSet, result *ApplyResult) {
	key := manifest.OpKey(planned.Op)
	record, err := e.ApplyOp(planned, set.get(key), &result.Notes)
	if err != nil {
		result.Errors = append(result.Errors, OpError{Op: planned.Op, Err: err.Error()})
		return
	}
	// A skipped op wrote nothing, so its record keeps the version that did.
	if record != nil {
		if planned.Action != ActionSkip {
			record.Version = strPtr(e.version())
		}
		set.set(key, record)
	}
	result.Applied = append(result.Applied, planned)
}

// hookSwaps pairs a stale json-hook record with the op in the same plan that adds a new
// command for the same hook (same file, event, item, runtime and component), keyed by the
// op's index with the removal's index as value. Each removal and op pairs at most once.
//
// TypeScript removes the old hook in one write and adds the new one in a second, so a crash
// between them loses the hook. Applying a pair as one write that adds the new entry before
// removing the old one is an intentional difference (decision 2026-12-03, ticket RIG-21).
func hookSwaps(plan []Planned, set *recordSet) map[int]int {
	swaps := map[int]int{}
	used := map[int]bool{}
	for ri, rem := range plan {
		old := rem.Record
		if rem.Action != ActionRemove || old == nil || old.Kind != manifest.KindJSONHook ||
			old.Event == nil || old.Command == nil {
			continue
		}
		item := ""
		if old.Item != nil {
			item = *old.Item
		}
		for oi, p := range plan {
			op := p.Op
			if used[oi] || op.Kind != manifest.KindJSONHook ||
				(p.Action != ActionCreate && p.Action != ActionUpdate) ||
				op.Path != old.Path || op.Runtime != old.Runtime || op.Component != old.Component ||
				op.Item != item || op.Event != *old.Event || manifest.HookIdentity(op.Command, op.Args) == manifest.HookIdentity(*old.Command, old.Args) ||
				set.get(manifest.OpKey(op)) != nil {
				continue
			}
			swaps[oi] = ri
			used[oi] = true
			break
		}
	}
	return swaps
}

// applyHookSwap applies a pair from hookSwaps: the new hook is written in place of the old
// one in a single write, and its record carries what the old one recorded (hookCreated,
// createdFile, createdDirs, replacedLinks, prev). On failure nothing was written and the old
// record stays, so the hook is never lost. A file that is gone has nothing to keep, so the
// pair is then applied as TypeScript does: the removal, then the op.
func (e *Engine) applyHookSwap(removal, planned Planned, set *recordSet, result *ApplyResult) {
	old := removal.Record
	if !exists(planned.Op.Path) {
		e.applyRemoval(removal, set, result)
		e.applyPlanned(planned, set, result)
		return
	}
	record, err := e.ApplyOp(planned, old, &result.Notes)
	if err != nil {
		result.Errors = append(result.Errors, OpError{Op: planned.Op, Err: err.Error()})
		return
	}
	record.Version = strPtr(e.version())
	set.delete(manifest.RecordKey(old))
	set.set(manifest.OpKey(planned.Op), record)
	result.Applied = append(result.Applied, removal, planned)
}

func (e *Engine) applyRemoval(planned Planned, set *recordSet, result *ApplyResult) {
	record := planned.Record
	res, err := e.UndoRecord(record, false)
	if err != nil {
		result.Errors = append(result.Errors, OpError{Op: planned.Op, Err: err.Error()})
		return
	}
	// Either way the configuration no longer produces it, so stop managing it; an item the
	// user changed is left as they have it instead of being offered again each run.
	set.delete(manifest.RecordKey(record))
	if res.Outcome == UndoKeptModified {
		// Its backup is no longer referenced, so say where the original is.
		note := record.Path + " was left as you changed it and is no longer managed"
		if truthy(record.Backup) {
			if original := manifest.ResolveBackup(e.Paths, *record.Backup); exists(original) {
				note += "; your original is saved at " + original
			}
		}
		result.Notes = append(result.Notes, note)
	} else {
		pruneCreatedDirs([]*manifest.Record{record})
		failed := restoreLinks([]*manifest.Record{record}, set.values())
		for _, r := range failed.order {
			result.Notes = append(result.Notes, failed.notes[r])
		}
	}
	result.Applied = append(result.Applied, planned)
}

// ---------------------------------------------------------------- status

// RecordState compares a record with its target.
func (e *Engine) RecordState(r *manifest.Record) (RecordState, error) {
	current, ok := readText(r.Path)
	if !ok {
		return StateMissing, nil
	}
	h, err := handlerFor(r.Kind)
	if err != nil {
		return "", err
	}
	return h.state(e, r, current)
}

// ---------------------------------------------------------------- uninstall

// UndoRecord reverts one record, leaving the target alone when it no longer holds what
// agent-config wrote unless force is set.
func (e *Engine) UndoRecord(r *manifest.Record, force bool) (UndoResult, error) {
	current, ok := readText(r.Path)
	if !ok {
		return UndoResult{Record: r, Outcome: UndoAlreadyGone}, nil
	}
	h, err := handlerFor(r.Kind)
	if err != nil {
		return UndoResult{}, err
	}
	return h.undo(e, r, current, force)
}

// pruneCreatedDirs removes directories agent-config created for these records, deepest first,
// once empty.
func pruneCreatedDirs(records []*manifest.Record) {
	seen := map[string]bool{}
	var dirs []string
	for _, r := range records {
		for _, d := range r.CreatedDirs {
			if !seen[d] {
				seen[d] = true
				dirs = append(dirs, d)
			}
		}
	}
	sort.SliceStable(dirs, func(i, j int) bool { return jsLen(dirs[i]) > jsLen(dirs[j]) })
	for _, dir := range dirs {
		// Already gone or not removable: leave it.
		if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
			_ = syscall.Rmdir(dir)
		}
	}
}

// linkFailures says why each link that could not be put back was not, by record in the order
// they failed.
type linkFailures struct {
	order []*manifest.Record
	notes map[*manifest.Record]string
	// retry holds, by record, the links that could not be made (not those whose place was
	// taken).
	retry map[*manifest.Record][]manifest.ReplacedLink
}

func (f *linkFailures) add(r *manifest.Record, note string) {
	if prev, ok := f.notes[r]; ok {
		f.notes[r] = prev + "; " + note
		return
	}
	f.order = append(f.order, r)
	f.notes[r] = note
}

// restoreLinks puts back the broken symlinks these undone records replaced. A link whose
// folder still holds other managed files moves to one of those records (remaining), to come
// back when the last one goes.
func restoreLinks(records, remaining []*manifest.Record) *linkFailures {
	failed := &linkFailures{notes: map[*manifest.Record]string{}, retry: map[*manifest.Record][]manifest.ReplacedLink{}}
	for _, r := range records {
		for _, link := range r.ReplacedLinks {
			lost := fmt.Sprintf("could not restore the symlink %s -> %s", link.Path, link.Target)
			if _, err := os.Lstat(link.Path); err == nil {
				var heir *manifest.Record
				for _, k := range remaining {
					if k != r && underLink(k.Path, link.Path) {
						heir = k
						break
					}
				}
				if heir == nil {
					failed.add(r, lost+": something else is there now")
					continue
				}
				links := make([]manifest.ReplacedLink, 0, len(heir.ReplacedLinks)+1)
				for _, l := range heir.ReplacedLinks {
					if l.Path != link.Path {
						links = append(links, l)
					}
				}
				heir.ReplacedLinks = append(links, link)
				// The folders created in the link's place go along, so the heir prunes them first.
				dirs := []string{}
				seen := map[string]bool{}
				inside := []string{}
				for _, d := range r.CreatedDirs {
					if underLink(d, link.Path) {
						inside = append(inside, d)
					}
				}
				for _, d := range append(append([]string{}, heir.CreatedDirs...), inside...) {
					if !seen[d] {
						seen[d] = true
						dirs = append(dirs, d)
					}
				}
				sort.SliceStable(dirs, func(i, j int) bool { return jsLen(dirs[i]) > jsLen(dirs[j]) })
				heir.CreatedDirs = dirs
				continue
			}
			// A link above the record's target held a directory.
			if err := restoreLink(link.Target, link.Path, link.Path != r.Path); err != nil {
				failed.add(r, lost+": "+err.Error())
				failed.retry[r] = append(failed.retry[r], link)
			}
		}
	}
	return failed
}

// Uninstall undoes, in reverse order of application, every record the filter accepts, and
// saves the manifest with the records that remain (the filtered-out ones and those kept
// because they were modified).
func (e *Engine) Uninstall(filter func(*manifest.Record) bool, force bool) ([]UndoResult, error) {
	m, err := manifest.Load(e.Paths.StatePaths().Manifest)
	if err != nil {
		return nil, err
	}
	var results []UndoResult
	var keepRev []*manifest.Record
	for i := len(m.Records) - 1; i >= 0; i-- {
		r := m.Records[i]
		if !filter(r) {
			keepRev = append(keepRev, r)
			continue
		}
		res, err := e.UndoRecord(r, force)
		if err != nil {
			return results, err
		}
		results = append(results, res)
		if res.Outcome == UndoKeptModified {
			keepRev = append(keepRev, r)
		}
	}
	keep := make([]*manifest.Record, 0, len(keepRev))
	for i := len(keepRev) - 1; i >= 0; i-- {
		keep = append(keep, keepRev[i])
	}
	var undone []*manifest.Record
	for _, res := range results {
		if res.Outcome != UndoKeptModified {
			undone = append(undone, res.Record)
		}
	}
	pruneCreatedDirs(undone)
	failed := restoreLinks(undone, keep)
	if retryFailedLinks && len(failed.retry) > 0 {
		// Windows: a record whose link could not be made stays, in manifest order, so
		// re-running uninstall retries the link once Developer Mode is on.
		kept := map[*manifest.Record]bool{}
		for _, r := range keep {
			kept[r] = true
		}
		keep = keep[:0:0]
		for _, r := range m.Records {
			if kept[r] {
				keep = append(keep, r)
			} else if links, ok := failed.retry[r]; ok {
				// Only the links still missing come back on the retry.
				r.ReplacedLinks = links
				keep = append(keep, r)
			}
		}
	}
	for i := range results {
		if note, ok := failed.notes[results[i].Record]; ok {
			if results[i].Note != "" {
				results[i].Note += "; " + note
			} else {
				results[i].Note = note
			}
		}
	}
	return results, e.save(keep)
}
