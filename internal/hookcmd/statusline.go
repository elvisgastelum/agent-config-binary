package hookcmd

import (
	"slices"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// StatusLineArg is the agi subcommand a status line runs.
const StatusLineArg = "statusline"

// StatusLinePointer is where the statusline item writes its entry in Claude Code settings.
var StatusLinePointer = []string{"statusLine"}

// StatusLineCommand is the statusLine command for the shim at shim: the quoted shim path then
// "statusline". statusLine has no exec form (Claude Code always runs it through a shell), so
// the path is double-quoted for sh and Git Bash.
func StatusLineCommand(shim string) string { return `"` + shim + `" ` + StatusLineArg }

// StatusLineValue is the statusLine object for the fixed user shim:
// {"type":"command","command":"\"<shim>\" statusline"}.
func StatusLineValue(p paths.Paths) *jsonc.Value {
	return jsonc.NewObject(
		jsonc.Member{Key: "type", Value: jsonc.NewString("command")},
		jsonc.Member{Key: "command", Value: jsonc.NewString(StatusLineCommand(ShimPath(p)))},
	)
}

// statusLineRunsShim reports whether a json-set of value at pointer is a statusLine entry
// that runs the shim at shim.
func statusLineRunsShim(shim string, pointer []string, value *jsonc.Value) bool {
	if !slices.Equal(pointer, StatusLinePointer) || value == nil {
		return false
	}
	cmd, ok := value.Get("command")
	return ok && cmd.Kind == jsonc.String && cmd.Str == StatusLineCommand(shim)
}

// opRunsShim reports whether op is a json-hook entry or a statusLine entry that runs the
// shim at shim.
func opRunsShim(shim string, op manifest.Op) bool {
	switch op.Kind {
	case manifest.KindJSONHook:
		return op.Command == shim
	case manifest.KindJSONSet:
		return statusLineRunsShim(shim, op.Pointer, op.Value)
	}
	return false
}
