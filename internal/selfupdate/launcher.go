package selfupdate

import (
	"github.com/elvisgastelum/agent-config/internal/hookcmd"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// LauncherTargetPath is the file the Windows hook launcher (RIG-105) reads to find agi.exe:
// <data dir>/bin/agi.target (docs/windows.md, "Decision"). Its content is LauncherTargetContent.
func LauncherTargetPath(p paths.Paths) string { return hookcmd.ShimTargetPath(p) }

// LauncherTargetContent is the target file's content for agiExe: the absolute path and "\n".
// Readers parse it with hookcmd.ParseShimTarget.
func LauncherTargetContent(agiExe string) string { return hookcmd.ShimTargetContent(agiExe) }
