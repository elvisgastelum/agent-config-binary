package migrate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// Result mirrors MigrationResult.
type Result struct {
	Moved    []string
	Warnings []string
}

// originalFields describe what was there before any install touched the target.
var originalFields = []string{"backup", "createdFile", "createdDirs", "trailingNewline", "prev", "existingDepth", "hookCreated"}

type move struct{ from, to string }

// exists is existsSync: follows symlinks, false on any error.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// rmForce is rmSync(path, {force: true}): only a missing path is ignored.
func rmForce(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// arrayIndex reports whether key is a canonical JS array index (below 2^32-1).
func arrayIndex(key string) (uint64, bool) {
	if key == "" || len(key) > 10 || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(key, 10, 64)
	if err != nil || n >= 4294967295 {
		return 0, false
	}
	return n, true
}

// canonicalize rewrites a parsed tree as JSON.parse would hold it: numbers in their JS
// spelling, integer-like keys first in ascending order, the rest in insertion order.
func canonicalize(v *jsonc.Value) {
	if v == nil {
		return
	}
	switch v.Kind {
	case jsonc.Number:
		v.Num = jsonc.CanonicalJSON(jsonc.NewNumber(v.Num))
	case jsonc.Array:
		for _, it := range v.Items {
			canonicalize(it)
		}
	case jsonc.Object:
		for _, m := range v.Members {
			canonicalize(m.Value)
		}
		sort.SliceStable(v.Members, func(i, j int) bool {
			x, okX := arrayIndex(v.Members[i].Key)
			y, okY := arrayIndex(v.Members[j].Key)
			switch {
			case okX && okY:
				return x < y
			default:
				return okX && !okY
			}
		})
	}
}

func parse(path, text string) (*jsonc.Value, error) {
	v, errs := jsonc.Parse(text, &jsonc.ParseOptions{DisallowComments: true})
	if len(errs) > 0 || v == nil {
		return nil, fmt.Errorf("%s is not valid JSON", path)
	}
	canonicalize(v)
	return v, nil
}

// set is JS assignment: an existing key keeps its position.
func set(obj *jsonc.Value, key string, val *jsonc.Value) {
	for i := range obj.Members {
		if obj.Members[i].Key == key {
			obj.Members[i].Value = val
			return
		}
	}
	obj.Members = append(obj.Members, jsonc.Member{Key: key, Value: val})
}

func del(obj *jsonc.Value, key string) {
	for i := range obj.Members {
		if obj.Members[i].Key == key {
			obj.Members = append(obj.Members[:i:i], obj.Members[i+1:]...)
			return
		}
	}
}

// get returns the member of an object; anything else has no members.
func get(v *jsonc.Value, key string) (*jsonc.Value, bool) {
	return v.Get(key)
}

func shallowCopy(v *jsonc.Value) *jsonc.Value {
	return &jsonc.Value{Kind: jsonc.Object, Members: append([]jsonc.Member(nil), v.Members...)}
}

// spread is {...v}: an object copies its members, a number or boolean spreads to nothing. null
// throws in the TypeScript CLI when its fields are read, and strings and arrays (which spread to
// index keys) are not emulated, so both come back as errors.
func spread(v *jsonc.Value) (*jsonc.Value, error) {
	if v == nil {
		return nil, errors.New("record is null")
	}
	switch v.Kind {
	case jsonc.Object:
		return shallowCopy(v), nil
	case jsonc.Number, jsonc.Bool:
		return jsonc.NewObject(), nil
	case jsonc.Null:
		return nil, errors.New("cannot read properties of null")
	}
	return nil, errors.New("cannot spread a string or array record")
}

func isObject(v *jsonc.Value) bool { return v != nil && v.Kind == jsonc.Object }

// truthy is JS truthiness of a parsed JSON value.
func truthy(v *jsonc.Value) bool {
	if v == nil {
		return false
	}
	switch v.Kind {
	case jsonc.Null:
		return false
	case jsonc.Bool:
		return v.Bool
	case jsonc.Number:
		f, err := strconv.ParseFloat(v.Num, 64)
		return err != nil || f != 0
	case jsonc.String:
		return v.Str != ""
	}
	return true
}

// jsString is the string JS gives a value inside Array.join.
func jsString(v *jsonc.Value) string {
	if v == nil {
		return ""
	}
	switch v.Kind {
	case jsonc.Bool:
		return strconv.FormatBool(v.Bool)
	case jsonc.Number:
		return v.Num
	case jsonc.String:
		return v.Str
	case jsonc.Array:
		return joinValues(v.Items, ",")
	case jsonc.Object:
		return "[object Object]"
	}
	return ""
}

func joinValues(items []*jsonc.Value, sep string) string {
	parts := make([]string, len(items))
	for i, it := range items {
		parts[i] = jsString(it)
	}
	return strings.Join(parts, sep)
}

// present returns the member when it exists and is not null (JS `??` skips both).
func present(r *jsonc.Value, name string) (*jsonc.Value, bool) {
	v, ok := get(r, name)
	if !ok || v == nil || v.Kind == jsonc.Null {
		return nil, false
	}
	return v, true
}

// key is r.kind, r.path and r.pointer?.join("/") ?? r.key ?? r.command ?? "" joined by NUL.
func key(r *jsonc.Value) (string, error) {
	if r == nil || r.Kind == jsonc.Null {
		return "", errors.New("cannot read properties of null")
	}
	kind, _ := get(r, "kind")
	path, _ := get(r, "path")
	third := ""
	if ptr, ok := present(r, "pointer"); ok {
		if ptr.Kind != jsonc.Array {
			return "", errors.New("pointer.join is not a function")
		}
		third = joinValues(ptr.Items, "/")
	} else if k, ok := present(r, "key"); ok {
		third = jsString(k)
	} else if c, ok := present(r, "command"); ok {
		third = jsString(c)
	}
	return jsString(kind) + "\x00" + jsString(path) + "\x00" + third, nil
}

// readManifest returns a shallow copy of the manifest with records forced to a list.
func readManifest(path string) (*jsonc.Value, error) {
	if !exists(path) {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := parse(path, string(data))
	if err != nil {
		return nil, err
	}
	if v.Kind == jsonc.Null {
		return nil, errors.New("manifest is null")
	}
	out := jsonc.NewObject()
	if isObject(v) {
		out = shallowCopy(v)
	}
	// Same rule as the main loader: records that are not a list count as none.
	if rec, ok := get(out, "records"); ok && rec.Kind == jsonc.Array {
		set(out, "records", rec)
	} else {
		set(out, "records", jsonc.NewArray())
	}
	return out, nil
}

func recordsOf(m *jsonc.Value) []*jsonc.Value {
	if m == nil {
		return nil
	}
	if rec, ok := get(m, "records"); ok && rec.Kind == jsonc.Array {
		return rec.Items
	}
	return nil
}

// writeManifest writes {version: 1, ...base, records}, keeping every other top-level field.
func writeManifest(path string, base *jsonc.Value, records []*jsonc.Value) error {
	out := jsonc.NewObject(jsonc.Member{Key: "version", Value: jsonc.NewNumber("1")})
	if base != nil {
		for _, m := range base.Members {
			set(out, m.Key, m.Value)
		}
	}
	set(out, "records", &jsonc.Value{Kind: jsonc.Array, Items: append([]*jsonc.Value{}, records...)})
	canonicalize(out)
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(jsonc.MarshalIndent(out, "  ")+"\n"), 0o666) //nolint:gosec // Node default mode
}

func uniquePath(path string) string {
	if !exists(path) {
		return path
	}
	for i := 2; ; i++ {
		if c := path + "-" + strconv.Itoa(i); !exists(c) {
			return c
		}
	}
}

// withOriginal keeps the current record but takes the originals from the older one.
func withOriginal(current, older *jsonc.Value) (*jsonc.Value, error) {
	merged, err := spread(current)
	if err != nil {
		return nil, err
	}
	for _, f := range originalFields {
		if v, ok := get(older, f); ok {
			set(merged, f, v)
		} else {
			del(merged, f)
		}
	}
	return merged, nil
}

func readdir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// planMoves decides where each old backup stamp goes and saves it to a journal before
// anything moves, so an interrupted merge resumes with the same names.
func planMoves(p paths.Paths, legacy string) ([]move, error) {
	journal := filepath.Join(legacy, "migration.json")
	if exists(journal) {
		return readJournal(journal)
	}
	state := p.StatePaths()
	legacyBackups := filepath.Join(legacy, "backups")
	taken := map[string]bool{}
	moves := []move{}
	var names []string
	if exists(legacyBackups) {
		var err error
		if names, err = readdir(legacyBackups); err != nil {
			return nil, err
		}
	}
	for _, name := range names {
		to := filepath.Join(state.Backups, name)
		for i := 2; exists(to) || taken[to]; i++ {
			to = filepath.Join(state.Backups, name+"-"+strconv.Itoa(i))
		}
		taken[to] = true
		moves = append(moves, move{from: filepath.Join(legacyBackups, name), to: to})
	}
	items := make([]*jsonc.Value, len(moves))
	for i, m := range moves {
		items[i] = jsonc.NewObject(
			jsonc.Member{Key: "from", Value: jsonc.NewString(m.from)},
			jsonc.Member{Key: "to", Value: jsonc.NewString(m.to)},
		)
	}
	doc := jsonc.NewObject(jsonc.Member{Key: "moves", Value: &jsonc.Value{Kind: jsonc.Array, Items: items}})
	if err := os.WriteFile(journal, []byte(jsonc.MarshalIndent(doc, "  ")+"\n"), 0o666); err != nil { //nolint:gosec // Node default mode
		return nil, err
	}
	return moves, nil
}

func readJournal(path string) ([]move, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	v, err := parse(path, string(data))
	if err != nil {
		return nil, err
	}
	list, ok := get(v, "moves")
	if !ok || list.Kind != jsonc.Array {
		return nil, fmt.Errorf("%s has no moves list", path)
	}
	moves := make([]move, 0, len(list.Items))
	for _, it := range list.Items {
		from, okF := get(it, "from")
		to, okT := get(it, "to")
		if !okF || !okT || from.Kind != jsonc.String || to.Kind != jsonc.String {
			return nil, fmt.Errorf("%s has a malformed move", path)
		}
		moves = append(moves, move{from: from.Str, to: to.Str})
	}
	return moves, nil
}

// relocate maps an old backup path to where its stamp moved; falsy values pass through. The
// stamp folder is matched with the OS separator, as manifest.ResolveBackup does; migrate.ts
// matches `${from}/`, the same on Linux and macOS, and never matches a Windows backup path.
func relocate(moves []move, backup *jsonc.Value) (*jsonc.Value, error) {
	// startsWith is only called inside the loop, so without moves anything is kept as it is.
	if !truthy(backup) || len(moves) == 0 {
		return backup, nil
	}
	if backup.Kind != jsonc.String {
		return nil, errors.New("backup.startsWith is not a function")
	}
	for _, m := range moves {
		if strings.HasPrefix(backup.Str, m.from+string(filepath.Separator)) {
			return jsonc.NewString(m.to + backup.Str[len(m.from):]), nil
		}
	}
	return backup, nil
}

// mapBackup is {...r, backup: fn(r.backup)}: the member keeps its position, and stays absent
// when the record had none.
func mapBackup(r *jsonc.Value, fn func(*jsonc.Value) (*jsonc.Value, error)) (*jsonc.Value, error) {
	out, err := spread(r)
	if err != nil {
		return nil, err
	}
	b, ok := get(out, "backup")
	if !ok {
		return out, nil
	}
	nb, err := fn(b)
	if err != nil {
		return nil, err
	}
	set(out, "backup", nb)
	return out, nil
}

// mergeState merges an old state folder into an existing new one and removes the old one.
func mergeState(p paths.Paths, legacy string, warnings *[]string) error {
	state := p.StatePaths()
	legacyManifest := filepath.Join(legacy, "manifest.json")
	old, err := readManifest(legacyManifest)
	if err != nil {
		return err
	}
	current, err := readManifest(state.Manifest)
	if err != nil {
		return err
	}

	moves, err := planMoves(p, legacy)
	if err != nil {
		return err
	}
	for _, m := range moves {
		// Already moved by an earlier, interrupted run.
		if !exists(m.from) && exists(m.to) {
			continue
		}
		if err := os.MkdirAll(state.Backups, 0o777); err != nil {
			return err
		}
		if err := os.Rename(m.from, m.to); err != nil {
			return err
		}
	}

	// Every old record is kept; the first one for a target the new install also manages lends
	// that record its originals, the rest are added as they are.
	var older []*jsonc.Value
	for _, r := range recordsOf(old) {
		o, err := mapBackup(r, func(b *jsonc.Value) (*jsonc.Value, error) { return relocate(moves, b) })
		if err != nil {
			return err
		}
		older = append(older, o)
	}
	firstByKey := map[string]int{}
	for i, r := range older {
		k, err := key(r)
		if err != nil {
			return err
		}
		if _, ok := firstByKey[k]; !ok {
			firstByKey[k] = i
		}
	}
	used := map[int]bool{}
	var records []*jsonc.Value
	for _, r := range recordsOf(current) {
		k, err := key(r)
		if err != nil {
			return err
		}
		idx, ok := firstByKey[k]
		if !ok || used[idx] {
			records = append(records, r)
			continue
		}
		used[idx] = true
		merged, err := withOriginal(r, older[idx])
		if err != nil {
			return err
		}
		records = append(records, merged)
	}
	// A resumed merge may find these already written; never add the same record twice.
	have := map[string]bool{}
	for _, r := range records {
		have[jsonc.Marshal(r)] = true
	}
	for i, r := range older {
		if !used[i] && !have[jsonc.Marshal(r)] {
			records = append(records, r)
		}
	}
	if err := writeManifest(state.Manifest, current, records); err != nil {
		return err
	}

	if err := rmForce(legacyManifest); err != nil {
		return err
	}
	if err := rmForce(filepath.Join(legacy, "migration.json")); err != nil {
		return err
	}
	_ = rmdir(filepath.Join(legacy, "backups")) // Already gone is fine.
	// Anything else in the old folder is kept, but out of the way, so this runs only once.
	if exists(legacy) {
		leftovers, err := readdir(legacy)
		if err != nil {
			return err
		}
		if len(leftovers) > 0 {
			aside := uniquePath(filepath.Join(state.Dir, "model-ladder-leftovers"))
			if err := os.Rename(legacy, aside); err != nil {
				return err
			}
			*warnings = append(*warnings, fmt.Sprintf("kept unrecognized files from %s in %s", legacy, aside))
		} else if err := rmdir(legacy); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// rmdir is rmdirSync: unlike os.Remove it never unlinks a file or a symlink.
func rmdir(dir string) error {
	if err := syscall.Rmdir(dir); err != nil {
		return &fs.PathError{Op: "rmdir", Path: dir, Err: err}
	}
	return nil
}

// updateMovedManifest points backup paths of a just-moved state folder at their new home.
func updateMovedManifest(p paths.Paths) error {
	manifestPath := p.StatePaths().Manifest
	m, err := readManifest(manifestPath)
	if err != nil || m == nil {
		return err
	}
	var records []*jsonc.Value
	for _, r := range recordsOf(m) {
		o, err := mapBackup(r, func(b *jsonc.Value) (*jsonc.Value, error) {
			if !truthy(b) {
				return b, nil
			}
			if b.Kind != jsonc.String {
				return nil, errors.New("backup is not a string")
			}
			return jsonc.NewString(manifest.ResolveBackup(p, b.Str)), nil
		})
		if err != nil {
			return err
		}
		records = append(records, o)
	}
	return writeManifest(manifestPath, m, records)
}

// LegacyLayout is migrateLegacyLayout: moves the pre-rename config and state into place.
func LegacyLayout(p paths.Paths) Result {
	result := Result{Moved: []string{}, Warnings: []string{}}
	legacy := p.LegacyDirs()
	config := filepath.Dir(p.ConfigPath())
	state := p.StatePaths()

	if exists(legacy.Config) && !exists(config) {
		err := os.MkdirAll(filepath.Dir(config), 0o777)
		if err == nil {
			err = os.Rename(legacy.Config, config)
		}
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("could not move %s: %v", legacy.Config, err))
		} else {
			result.Moved = append(result.Moved, legacy.Config)
		}
	}
	if !exists(legacy.State) {
		return result
	}
	if !exists(state.Dir) {
		err := os.MkdirAll(filepath.Dir(state.Dir), 0o777)
		if err == nil {
			err = os.Rename(legacy.State, state.Dir)
		}
		if err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("could not move %s: %v", legacy.State, err))
			return result
		}
		result.Moved = append(result.Moved, legacy.State)
		// The move is done; updating backup paths is a convenience (they also resolve when used).
		if err := updateMovedManifest(p); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf(
				"moved %s, but could not update the backup paths in its manifest (%v); they are resolved when used",
				legacy.State, err))
		}
		return result
	}
	if err := mergeState(p, legacy.State, &result.Warnings); err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("could not merge %s: %v", legacy.State, err))
	} else {
		result.Moved = append(result.Moved, legacy.State)
	}
	return result
}
