// Package hookcmd defines how agent-config writes Claude Code hook entries: exec form,
// never shell form, as decided in docs/windows.md ("Hook shell, entry form and the fixed
// shim").
//
// At user scope an entry calls a fixed shim, an absolute path under the data dir, so that
// switching install channels (install.sh, Homebrew, AUR) needs no re-apply: the shim finds
// whichever agi is installed. At project scope the committed entry calls "agi" on PATH, and
// onFailure "block" on guard events makes a missing agi fail closed.
//
// On Windows the shim at ShimPath is the launcher .exe from the release zip. It runs the
// agi.exe named in ShimTargetPath, which the Windows install channels and self-update write;
// apply writes neither (ShimOp returns ErrWindowsShim). When no agi is found the launcher
// (RIG-105) prints NotFoundLine and exits 2. Project-scope entries are the same on every OS.
//
// The package is the shared contract for the hook-writing commands and for agi doctor:
// Hook builds the json-hook op, ShimOp the file op for the shim, ReconcilePlan and
// PruneShim keep the shim for exactly as long as an installed hook needs it, and
// CheckProjectHooks is the doctor warning for a project whose hooks cannot find agi.
package hookcmd
