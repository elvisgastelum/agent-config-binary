// Package tscheckout removes the TypeScript checkout and wrappers that detect.FindTSInstall
// finds, as the last step of finish-upgrade (RIG-71 calls it). A plan is built first and
// refuses unless the checkout is provably a TypeScript agent-config checkout; Go-owned paths
// inside it (the shim directory, the running binary) are kept, and symlinks are never followed.
package tscheckout

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// maxPackageJSON bounds how much of package.json is read.
const maxPackageJSON = 64 << 10

// Kind says what an Item is.
type Kind int

const (
	// Wrapper is a TypeScript wrapper script or the agi symlink.
	Wrapper Kind = iota
	// Checkout is the whole checkout directory.
	Checkout
	// CheckoutEntry is one entry of a checkout that holds a kept Go path.
	CheckoutEntry
)

// Item is one path to remove.
type Item struct {
	Path string
	Kind Kind
}

// Plan is what NewPlan decided to remove and keep.
type Plan struct {
	// Items are in removal order: symlink wrappers, regular-file wrappers, then the checkout
	// or its entries.
	Items []Item
	// Kept are Go-owned paths inside the checkout that are left in place, sorted.
	Kept []string
	// Left are TypeScript wrappers that run another provable checkout than the planned one,
	// sorted. They stay with it, so detect still finds both and a later run removes them.
	Left []string

	p        paths.Paths
	checkout string
}

// RefusedError says the checkout is not provably a TypeScript agent-config checkout; nothing
// is removed.
type RefusedError struct {
	Path, Reason string
}

// Error implements error.
func (e *RefusedError) Error() string { return "refusing to remove " + e.Path + ": " + e.Reason }

// within reports whether child is parent or inside it, on cleaned paths.
func within(child, parent string) bool {
	if child == parent {
		return true
	}
	if !strings.HasSuffix(parent, string(filepath.Separator)) {
		parent += string(filepath.Separator)
	}
	return strings.HasPrefix(child, parent)
}

// resolve evaluates symlinks in the longest existing prefix of path, so two spellings of one
// directory compare equal.
func resolve(path string) string {
	path = filepath.Clean(path)
	rest := ""
	for p := path; ; p = filepath.Dir(p) {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			if rest == "" {
				return r
			}
			return filepath.Join(r, rest)
		}
		if filepath.Dir(p) == p {
			return path
		}
		if rest == "" {
			rest = filepath.Base(p)
		} else {
			rest = filepath.Join(filepath.Base(p), rest)
		}
	}
}

// isAncestorFile reports whether dir is path or one of its existing ancestors, compared as
// files (os.SameFile), so symlinked or case-folded spellings cannot hide it.
func isAncestorFile(dir os.FileInfo, path string) bool {
	if path == "" {
		return false
	}
	for a := filepath.Clean(path); ; a = filepath.Dir(a) {
		if fi, err := os.Stat(a); err == nil && os.SameFile(fi, dir) {
			return true
		}
		if filepath.Dir(a) == a {
			return false
		}
	}
}

// verifyCheckout proves c is a TypeScript agent-config checkout agi may remove.
func verifyCheckout(p paths.Paths, c string) error {
	refuse := func(reason string) error { return &RefusedError{Path: c, Reason: reason} }
	if !filepath.IsAbs(c) {
		return refuse("not an absolute path")
	}
	info, err := os.Lstat(c)
	if err != nil {
		return refuse("cannot read it: " + err.Error())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return refuse("is a symlink")
	}
	if !info.IsDir() {
		return refuse("not a directory")
	}
	if filepath.Dir(c) == c {
		return refuse("is a filesystem root")
	}
	guards := []string{p.Home(), p.StatePaths().Dir, filepath.Dir(p.ConfigPath())}
	for _, g := range guards {
		if g == "" {
			continue
		}
		if within(resolve(g), resolve(c)) || isAncestorFile(info, g) {
			return refuse("holds the home, config or state directory")
		}
	}
	if fi, err := os.Lstat(filepath.Join(c, "dist", "cli.mjs")); err != nil || !fi.Mode().IsRegular() {
		return refuse("no regular dist/cli.mjs")
	}
	pj := filepath.Join(c, "package.json")
	fi, err := os.Lstat(pj)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxPackageJSON {
		return refuse("no regular package.json")
	}
	data, err := os.ReadFile(pj)
	if err != nil {
		return refuse("cannot read package.json")
	}
	var pkg struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(data, &pkg) != nil || (pkg.Name != "agent-config" && pkg.Name != "model-ladder") {
		return refuse("package.json is not agent-config")
	}
	if _, err := os.Lstat(filepath.Join(c, ".git")); err != nil {
		return refuse("no .git")
	}
	return nil
}

// keepPaths are the Go-owned paths a checkout removal must never touch.
func keepPaths(p paths.Paths) []string {
	keep := []string{filepath.Dir(hookcmd.ShimPath(p))}
	if exe, err := os.Executable(); err == nil {
		keep = append(keep, filepath.Clean(exe))
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			keep = append(keep, filepath.Clean(r))
		}
	}
	return keep
}

// NewPlan decides what to remove for t. It only reads. A checkout that is not provably a
// TypeScript one yields a *RefusedError and no plan, wrappers included.
func NewPlan(p paths.Paths, t detect.TSInstall) (*Plan, error) {
	pl := &Plan{p: p}
	var links, files []string
	for _, w := range t.Wrappers {
		info, err := os.Lstat(w)
		if err != nil {
			continue
		}
		isLink := info.Mode()&os.ModeSymlink != 0
		if !isLink && !info.Mode().IsRegular() {
			continue
		}
		home, ok := detect.WrapperHome(w)
		if !ok {
			continue
		}
		if home != "" && t.Checkout != "" && resolve(home) != resolve(t.Checkout) && verifyCheckout(p, filepath.Clean(home)) == nil {
			pl.Left = append(pl.Left, w)
			continue
		}
		if isLink {
			links = append(links, w)
		} else {
			files = append(files, w)
		}
	}
	sort.Strings(pl.Left)
	sort.Strings(links)
	sort.Strings(files)
	for _, w := range append(links, files...) {
		pl.Items = append(pl.Items, Item{Path: w, Kind: Wrapper})
	}
	if t.Checkout == "" {
		return pl, nil
	}
	c := filepath.Clean(t.Checkout)
	if err := verifyCheckout(p, c); err != nil {
		return nil, err
	}
	pl.checkout = c
	rc := resolve(c)
	keeps := keepPaths(p)
	var inside []string
	for _, k := range keeps {
		rk := resolve(k)
		if within(rc, rk) {
			return nil, &RefusedError{Path: c, Reason: "it is inside agi's own directory " + k}
		}
		if within(rk, rc) {
			// Spell the kept path under c, so planned paths keep the caller's spelling.
			rel, err := filepath.Rel(rc, rk)
			if err != nil {
				return nil, &RefusedError{Path: c, Reason: "cannot place " + k + " in it"}
			}
			inside = appendUnique(inside, filepath.Join(c, rel))
		}
		// A kept path spelled under c may cross a symlink inside the checkout (bin -> lib):
		// keep that spelling as written too, so the link is never planned for removal.
		if ck := filepath.Clean(k); within(ck, c) {
			inside = appendUnique(inside, ck)
		}
	}
	if len(inside) == 0 {
		pl.Items = append(pl.Items, Item{Path: c, Kind: Checkout})
	} else if err := pl.descend(c, inside); err != nil {
		return nil, err
	}
	// Fail closed: no path the plan removes whole may be a kept path or hold one, however
	// the two are spelled.
	for _, it := range pl.Items {
		if it.Kind == Wrapper {
			continue
		}
		for _, k := range append(append([]string{}, keeps...), inside...) {
			if holdsPath(it.Path, k) {
				return nil, &RefusedError{Path: c, Reason: it.Path + " holds agi's own " + k}
			}
		}
		info, err := os.Lstat(it.Path)
		if err != nil {
			continue
		}
		for _, k := range keeps {
			if isAncestorFile(info, k) {
				return nil, &RefusedError{Path: c, Reason: it.Path + " holds agi's own " + k}
			}
		}
	}
	sort.Strings(pl.Kept)
	return pl, nil
}

// holdsPath reports whether path is k or holds it, comparing the raw and the cleaned spellings.
func holdsPath(path, k string) bool {
	return within(k, path) || within(filepath.Clean(k), filepath.Clean(path))
}

func appendUnique(list []string, s string) []string {
	for _, v := range list {
		if v == s {
			return list
		}
	}
	return append(list, s)
}

// descend lists dir, keeping Go-owned paths and removing every other entry.
func (pl *Plan) descend(dir string, keep []string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return &RefusedError{Path: dir, Reason: "cannot list it: " + err.Error()}
	}
	for _, e := range entries {
		child := filepath.Join(dir, e.Name())
		isKept, holds := false, false
		for _, k := range keep {
			if k == child {
				isKept = true
			} else if within(k, child) {
				holds = true
			}
		}
		switch {
		case isKept:
			pl.addKept(child)
		case holds:
			info, err := os.Lstat(child)
			if err == nil && info.Mode().IsDir() {
				if err := pl.descend(child, keep); err != nil {
					return err
				}
			} else {
				pl.addKept(child)
			}
		default:
			pl.Items = append(pl.Items, Item{Path: child, Kind: CheckoutEntry})
		}
	}
	return nil
}

func (pl *Plan) addKept(path string) {
	for _, k := range pl.Kept {
		if k == path {
			return
		}
	}
	pl.Kept = append(pl.Kept, path)
}

// Lines is the dry-run listing: "remove <path>" per item, "keep <path>" per kept path, then
// "leave <path>" per wrapper of another checkout.
// A nil or empty plan gives nil.
func (pl *Plan) Lines(tildify func(string) string) []string {
	if pl == nil {
		return nil
	}
	if tildify == nil {
		tildify = func(s string) string { return s }
	}
	var out []string
	for _, it := range pl.Items {
		out = append(out, "remove "+tildify(it.Path))
	}
	for _, k := range pl.Kept {
		out = append(out, "keep "+tildify(k))
	}
	for _, w := range pl.Left {
		out = append(out, "leave "+tildify(w))
	}
	return out
}

// Empty reports whether the plan removes nothing.
func (pl *Plan) Empty() bool { return pl == nil || len(pl.Items) == 0 }

// Failure is a path that could not be removed, with the command that finishes the job.
// Command is "" when the checkout is no longer provably TypeScript: nothing is safe to run.
type Failure struct {
	Path    string
	Err     error
	Command string
}

// Result is what Execute did.
type Result struct {
	Removed []string
	// Skipped are items that were no longer a TypeScript target or already gone at execute time.
	Skipped []string
	Failed  []Failure
}

// Commands lists each non-empty Failure Command, in order.
func (r Result) Commands() []string {
	var out []string
	for _, f := range r.Failed {
		if f.Command != "" {
			out = append(out, f.Command)
		}
	}
	return out
}

// OK reports whether nothing failed.
func (r Result) OK() bool { return len(r.Failed) == 0 }

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// removeCommand is the shell command that removes path, with sudo after a permission error.
func removeCommand(kind Kind, path string, err error) string {
	cmd := "rm -rf -- " + shellQuote(path)
	if kind == Wrapper {
		cmd = "rm -f -- " + shellQuote(path)
	}
	if errors.Is(err, fs.ErrPermission) {
		cmd = "sudo " + cmd
	}
	return cmd
}

// Execute removes the items, re-checking each one right before it goes. A failure does not
// stop the rest.
func (pl *Plan) Execute() Result {
	var r Result
	if pl == nil {
		return r
	}
	// The checkout is proven again once, before anything goes: its entries cannot be proven
	// one by one, since removing .git or package.json breaks the proof for the rest. When it
	// changed since the plan, nothing is removed (wrappers included, so detect still finds
	// it) and the run fails without a command: there is nothing safe to suggest.
	if pl.checkout != "" {
		if err := verifyCheckout(pl.p, pl.checkout); err != nil {
			for _, it := range pl.Items {
				r.Skipped = append(r.Skipped, it.Path)
			}
			r.Failed = append(r.Failed, Failure{Path: pl.checkout, Err: err})
			return r
		}
	}
	for _, it := range pl.Items {
		info, err := os.Lstat(it.Path)
		if err != nil {
			r.Skipped = append(r.Skipped, it.Path)
			continue
		}
		if it.Kind == Wrapper {
			if (info.Mode()&os.ModeSymlink == 0 && !info.Mode().IsRegular()) || !detect.IsWrapper(it.Path) {
				r.Skipped = append(r.Skipped, it.Path)
				continue
			}
			err = os.Remove(it.Path)
		} else {
			err = os.RemoveAll(it.Path)
		}
		if err != nil {
			r.Failed = append(r.Failed, Failure{Path: it.Path, Err: err, Command: removeCommand(it.Kind, it.Path, err)})
			continue
		}
		r.Removed = append(r.Removed, it.Path)
	}
	return r
}
