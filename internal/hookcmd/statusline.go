package hookcmd

import (
	"slices"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// StatusLineArg is the agi subcommand a status line runs.
const StatusLineArg = "statusline"

// StatusLinePointer is where the statusline item writes its entry in Claude Code settings.
var StatusLinePointer = []string{"statusLine"}

// StatusLineCommand is the statusLine command for the shim at shim. statusLine has no exec
// form: Claude Code runs it through sh on macOS and Linux, and on Windows through Git Bash when
// it is installed, else PowerShell (https://code.claude.com/docs/en/statusline). On macOS and
// Linux the shim path is double-quoted, then "statusline". The Windows form uses forward slashes
// (the statusline doc's advice) and, when the path is a plain word, no quotes, so the same string
// runs in Git Bash and PowerShell; otherwise it is single-quoted for Git Bash, the Windows shell
// docs/windows.md requires. No single quoting is valid in both: a quoted first word is a
// PowerShell parse error without "&", and a leading "&" is a bash syntax error.
func StatusLineCommand(shim string) string {
	if goos != "windows" {
		return `"` + shim + `" ` + StatusLineArg
	}
	p := strings.ReplaceAll(shim, `\`, "/")
	if !plainShellWord(p) {
		p = shQuote(p)
	}
	return p + " " + StatusLineArg
}

// plainShellWord reports whether s is non-empty, made only of letters, digits and _ . / : - ~ +,
// and does not start with - or ~, so Git Bash and PowerShell both read it as one literal word.
func plainShellWord(s string) bool {
	if s == "" || s[0] == '-' || s[0] == '~' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("_./:-~+", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// StatusLineValue is the statusLine object for the fixed user shim:
// {"type":"command","command":"<StatusLineCommand of the shim>"}. statusLine has no exec form;
// Claude Code runs the command through sh on macOS and Linux, and on Windows through Git Bash
// when installed, else PowerShell (https://code.claude.com/docs/en/statusline).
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
