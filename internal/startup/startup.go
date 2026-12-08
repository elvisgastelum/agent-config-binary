// Package startup runs the checks that come before every command: it refuses a layout older
// than 0.26, tells about a TypeScript install agi has not taken over, and re-applies the saved
// configuration once after a package-manager upgrade (Reapply).
package startup

import (
	"io"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/handoff/detect"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

// RefusedError is returned by Check when the layout is older than 0.26.
type RefusedError struct {
	// Layout is what was found.
	Layout detect.OlderLayout
	// Message is the refusal text, ending with a newline.
	Message string
}

// Error returns the refusal text without its trailing newline.
func (e *RefusedError) Error() string {
	return strings.TrimSuffix(e.Message, "\n")
}

// Check runs before every command except agi hook and agi statusline. It refuses an older
// layout before anything touches the disk, then writes the TypeScript hand-off notice to w
// when a TypeScript install is found. It changes nothing on disk.
func Check(p paths.Paths, w io.Writer) error {
	if l := detect.FindOlderLayout(p); l.Found() {
		return &RefusedError{Layout: l, Message: l.Message(detect.Tildify(p))}
	}
	if t := detect.FindTSInstall(p); t.Found() {
		// A notice that cannot be written never fails the command.
		_, _ = io.WriteString(w, t.Notice(detect.Tildify(p)))
	}
	return nil
}
