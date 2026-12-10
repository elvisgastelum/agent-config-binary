package hookcmd

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/ops"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// ShimItem is the manifest item of the shim file op.
const ShimItem = "agi-hook-shim"

// ShimEnv is the environment variable the shim exports before it runs agi, so a shim that
// runs itself again stops. The agi entrypoint unsets it at startup, so processes agi starts
// can reach the shim again.
const ShimEnv = "AGI_HOOK_SHIM"

// ShimTargetName is the file next to the Windows shim that names the agi.exe to run.
const ShimTargetName = "agi.target"

// ErrWindowsShim is returned by ShimOp on Windows: the shim at ShimPath there is the launcher
// .exe from the release zip (RIG-62), not a file agi writes. The launcher runs the agi.exe
// named in ShimTargetPath; apply writes neither file.
var ErrWindowsShim = errors.New("hookcmd: the Windows hook shim is a launcher .exe shipped in the release zip, not written by agi")

// ShimTargetPath is the Windows shim target file: <data dir>/bin/agi.target. The launcher
// (RIG-105) reads it; the Windows install channels and self-update write it. agi apply never
// does.
func ShimTargetPath(p paths.Paths) string {
	return filepath.Join(p.DataDir(), "bin", ShimTargetName)
}

// ShimTargetContent is the content of the shim target file for the agi at agiExe.
func ShimTargetContent(agiExe string) string { return agiExe + "\n" }

// ParseShimTarget reads the agi path from the shim target file: it strips a leading UTF-8
// BOM and one trailing line break, and rejects an empty file, more than one line and a path
// that is not absolute.
func ParseShimTarget(data []byte) (string, error) {
	s := strings.TrimPrefix(string(data), "\ufeff")
	if t, ok := strings.CutSuffix(s, "\r\n"); ok {
		s = t
	} else {
		s = strings.TrimSuffix(s, "\n")
	}
	if s == "" {
		return "", errors.New("hookcmd: shim target is empty")
	}
	if strings.ContainsAny(s, "\r\n") {
		return "", errors.New("hookcmd: shim target has more than one line")
	}
	if !isAbs(s) {
		return "", errors.New("hookcmd: shim target is not an absolute path: " + s)
	}
	return s, nil
}

// isAbs reports whether s is absolute for the package goos, never the host: a leading / off
// Windows, a drive path (C:\ or C:/) or a UNC path (\\server\share\...) on Windows.
func isAbs(s string) bool {
	if goos != "windows" {
		return strings.HasPrefix(s, "/")
	}
	if len(s) >= 3 && (s[1] == ':') && (s[2] == '\\' || s[2] == '/') {
		c := s[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	if strings.HasPrefix(s, `\\`) {
		server, rest, ok := strings.Cut(s[2:], `\`)
		share, _, _ := strings.Cut(rest, `\`)
		return ok && server != "" && share != ""
	}
	return false
}

// DefaultBinDirs are the directories a channel installs agi into, searched after PATH:
// install.sh (~/.local/bin), Homebrew (macOS ARM, macOS Intel and Linux) and the AUR.
func DefaultBinDirs(p paths.Paths) []string {
	return []string{
		filepath.Join(p.Home(), ".local", "bin"),
		"/opt/homebrew/bin",
		"/usr/local/bin",
		"/home/linuxbrew/.linuxbrew/bin",
		"/usr/bin",
	}
}

// shQuote single-quotes s for a POSIX shell.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// ShimScript is the POSIX sh shim written at shimPath. Its content is fixed for a given
// shimPath and binDirs: no timestamps and no agi path. It runs the first executable "agi"
// found in each PATH entry (empty entries skipped, no glob expansion), then in each of
// binDirs, other than the shim itself, passing arguments, stdin, stdout, stderr and the
// exit code through. The shim is skipped by path and by file identity (-ef), so a PATH
// entry spelled differently or a symlink to the shim does not match; as a last resort an
// exported ShimEnv stops a shim that runs itself again, with its own stderr line and exit 2.
// When there is no agi it prints an install line to stderr and exits 2, which Claude Code
// treats as a block. It uses no external command.
func ShimScript(shimPath string, binDirs []string) string {
	notFound := shQuote(notFoundPosix())
	reentered := shQuote("agi: hook shim re-entered itself; check that " + shimPath + " is not the agi on PATH")
	var b strings.Builder
	b.WriteString("#!/bin/sh\n")
	b.WriteString("# Written by agent-config. Runs the installed agi, wherever the install channel put it.\n")
	b.WriteString("if [ -n \"$" + ShimEnv + "\" ]; then\n")
	b.WriteString("  echo " + reentered + " >&2\n")
	b.WriteString("  exit 2\n")
	b.WriteString("fi\n")
	b.WriteString(ShimEnv + "=1\n")
	b.WriteString("export " + ShimEnv + "\n")
	b.WriteString("self=" + shQuote(shimPath) + "\n")
	b.WriteString("set -f\n")
	b.WriteString("IFS=:\n")
	b.WriteString("for d in $PATH; do\n")
	b.WriteString("  [ -n \"$d\" ] || continue\n")
	b.WriteString("  if [ \"$d/agi\" != \"$self\" ] && ! [ \"$d/agi\" -ef \"$self\" ] && [ -f \"$d/agi\" ] && [ -x \"$d/agi\" ]; then\n")
	b.WriteString("    exec \"$d/agi\" \"$@\"\n")
	b.WriteString("  fi\n")
	b.WriteString("done\n")
	b.WriteString("unset IFS\n")
	b.WriteString("set +f\n")
	b.WriteString("for d in")
	for _, d := range binDirs {
		b.WriteString(" " + shQuote(d))
	}
	b.WriteString("; do\n")
	b.WriteString("  if [ \"$d/agi\" != \"$self\" ] && ! [ \"$d/agi\" -ef \"$self\" ] && [ -f \"$d/agi\" ] && [ -x \"$d/agi\" ]; then\n")
	b.WriteString("    exec \"$d/agi\" \"$@\"\n")
	b.WriteString("  fi\n")
	b.WriteString("done\n")
	b.WriteString("echo " + notFound + " >&2\n")
	b.WriteString("exit 2\n")
	return b.String()
}

// ShimOp is the file op that writes the shim. On Windows it returns ErrWindowsShim.
func ShimOp(p paths.Paths) (manifest.Op, error) {
	if goos == "windows" {
		return manifest.Op{}, ErrWindowsShim
	}
	path := ShimPath(p)
	return manifest.Op{
		Kind:       manifest.KindFile,
		Runtime:    "claude",
		Component:  "hook-shim",
		Path:       path,
		Label:      "hook shim",
		Item:       ShimItem,
		Content:    ShimScript(path, DefaultBinDirs(p)),
		Executable: true,
	}, nil
}

// recordNeedsShim reports whether a record is a json-hook entry or a statusLine entry that
// runs the shim.
func recordNeedsShim(shim string, r *manifest.Record) bool {
	switch r.Kind {
	case manifest.KindJSONHook:
		return r.Command != nil && *r.Command == shim
	case manifest.KindJSONSet:
		return statusLineRunsShim(shim, r.Pointer, r.Value)
	}
	return false
}

// NeedsShim reports whether any json-hook or statusLine op or record runs the shim, so the
// shim must stay.
func NeedsShim(p paths.Paths, hookOps []manifest.Op, records []*manifest.Record) bool {
	shim := ShimPath(p)
	for _, op := range hookOps {
		if opRunsShim(shim, op) {
			return true
		}
	}
	for _, r := range records {
		if recordNeedsShim(shim, r) {
			return true
		}
	}
	return false
}

// isShimRecord reports whether r is a shim file record, whatever path it was written at.
func isShimRecord(r *manifest.Record) bool {
	return r.Kind == manifest.KindFile && r.Item != nil && *r.Item == ShimItem
}

func findShimRecord(shim string, records []*manifest.Record) *manifest.Record {
	for _, r := range records {
		if isShimRecord(r) && r.Path == shim {
			return r
		}
	}
	return nil
}

// ReconcilePlan completes plan so the shim is installed exactly while a hook needs it. The
// hooks that remain are the recorded json-hook and statusLine records the plan does not
// remove plus the planned json-hook and statusLine ops that are created, updated or
// unchanged. When they need the shim it inserts the shim op (unless plan has it) before the
// first json-hook or shim statusLine op, so no hook points
// at a missing shim if the write fails. Removals go at the end, after the hooks: the shim
// when nothing needs it any more, and any shim record written at another path than the
// current one (the data dir moved). A shim record is never removed while a remaining hook
// record or a planned hook op still runs it (PruneShim clears it later), and a removal of the
// current-path shim record in plan is dropped while hooks need that shim.
func ReconcilePlan(e *ops.Engine, plan []ops.Planned, recorded []*manifest.Record) ([]ops.Planned, error) {
	shim := ShimPath(e.Paths)
	removed := map[string]bool{}
	superseded := map[string]bool{}
	var hookOps []manifest.Op
	hasShim := false
	firstHook := -1
	for i, pl := range plan {
		switch pl.Action {
		case ops.ActionRemove:
			if pl.Record != nil {
				removed[manifest.RecordKey(pl.Record)] = true
			}
		case ops.ActionCreate, ops.ActionUpdate, ops.ActionUnchanged:
			superseded[manifest.OpKey(pl.Op)] = true
			if pl.Op.Kind == manifest.KindJSONHook || opRunsShim(shim, pl.Op) {
				hookOps = append(hookOps, pl.Op)
				if firstHook < 0 {
					firstHook = i
				}
			}
			if pl.Op.Kind == manifest.KindFile && pl.Op.Path == shim {
				hasShim = true
			}
		}
	}
	// A record the plan rewrites counts by its planned op, not its old content: a statusLine
	// record is keyed by path and pointer, so its command (an old shim path) changes in place.
	var remaining []*manifest.Record
	for _, r := range recorded {
		if key := manifest.RecordKey(r); !removed[key] && !superseded[key] {
			remaining = append(remaining, r)
		}
	}
	needs := NeedsShim(e.Paths, hookOps, remaining)
	shimRec := findShimRecord(shim, recorded)
	out := plan
	if needs {
		out = make([]ops.Planned, 0, len(plan)+1)
		for _, pl := range plan {
			if pl.Action == ops.ActionRemove && pl.Record != nil && isShimRecord(pl.Record) && pl.Record.Path == shim {
				continue
			}
			out = append(out, pl)
		}
		firstHook = -1
		for i, pl := range out {
			if pl.Action != ops.ActionRemove && (pl.Op.Kind == manifest.KindJSONHook || opRunsShim(shim, pl.Op)) {
				firstHook = i
				break
			}
		}
		plan = out
	}
	if needs && !hasShim {
		op, err := ShimOp(e.Paths)
		if err != nil {
			return plan, err
		}
		pl, err := e.PlanOp(op, shimRec)
		if err != nil {
			return plan, err
		}
		at := firstHook
		if at < 0 {
			at = len(plan)
		}
		out = make([]ops.Planned, 0, len(plan)+1)
		out = append(out, plan[:at]...)
		out = append(out, pl)
		out = append(out, plan[at:]...)
	}
	for _, r := range recorded {
		if !isShimRecord(r) || removed[manifest.RecordKey(r)] {
			continue
		}
		if r.Path == shim && needs {
			continue
		}
		if shimInUse(r.Path, hookOps, remaining) {
			continue
		}
		out = append(out, ops.PlanRemoval(r))
	}
	return out, nil
}

// shimInUse reports whether a planned json-hook or statusLine op or a remaining json-hook or
// statusLine record runs the shim at path.
func shimInUse(path string, hookOps []manifest.Op, remaining []*manifest.Record) bool {
	for _, op := range hookOps {
		if opRunsShim(path, op) {
			return true
		}
	}
	for _, r := range remaining {
		if recordNeedsShim(path, r) {
			return true
		}
	}
	return false
}

// PruneShim removes the shim after Engine.Uninstall when no remaining manifest record needs
// it, and does nothing otherwise. A shim record at a stale path is pruned too once no hook
// record runs it. force is passed to the uninstall.
func PruneShim(e *ops.Engine, force bool) ([]ops.UndoResult, error) {
	m, err := manifest.Load(e.Paths.StatePaths().Manifest)
	if err != nil {
		return nil, err
	}
	return e.Uninstall(func(r *manifest.Record) bool {
		if !isShimRecord(r) {
			return false
		}
		for _, o := range m.Records {
			if recordNeedsShim(r.Path, o) {
				return false
			}
		}
		return true
	}, force)
}
