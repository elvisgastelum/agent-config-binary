package manifest

import (
	"strings"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Kind is the kind of an Op or Record.
type Kind string

// Operation kinds.
const (
	KindFile        Kind = "file"
	KindBlock       Kind = "block"
	KindJSONSet     Kind = "json-set"
	KindJSONHook    Kind = "json-hook"
	KindFrontmatter Kind = "frontmatter"
)

// Markers are BEGIN/END marker pairs: the first pair is written, later pairs are older
// markers replaced in place.
type Markers [][2]string

// HookCreated says how much of a hook's structure an install created.
type HookCreated string

// What a json-hook install created.
const (
	HookCreatedHooks HookCreated = "hooks"
	HookCreatedEvent HookCreated = "event"
	HookCreatedGroup HookCreated = "group"
	HookCreatedEntry HookCreated = "entry"
)

// LadderItem is the item every record without one is tagged with on load.
const LadderItem = "model-ladder@user"

// Op is one planned edit (the TypeScript Op union). Each field notes the kinds that use it.
type Op struct {
	Kind      Kind
	Runtime   tiers.Runtime
	Component string
	Path      string
	Label     string
	// Item is "" when absent.
	Item string
	// Content is the text of a file or block.
	Content string
	// Executable marks a file op.
	Executable bool
	// Markers is for block ops; nil means agent-config's own block.
	Markers Markers
	// Conflict is for block ops.
	Conflict string
	// Pointer and Value are for json-set ops.
	Pointer []string
	Value   *jsonc.Value
	// RequireParent is for json-set ops.
	RequireParent bool
	// Event, Matcher and Command are for json-hook ops.
	Event, Matcher, Command string
	// Args is for json-hook ops: the argument vector of an exec-form entry, written as the
	// entry's "args". nil is a shell-form entry (the TypeScript behavior). Command and Args
	// together identify the hook.
	Args []string
	// OnFailure is for json-hook ops: "block" or "continue" is written as the entry's
	// "onFailure"; "" omits it. It is not part of the hook's identity.
	OnFailure string
	// Key, FrontmatterValue (the "value" field) and RequireFile are for frontmatter ops.
	Key              string
	FrontmatterValue string
	RequireFile      bool
}

// HookIdentity is what identifies a hook: its command when args is nil (shell form), else
// the command and the args joined by the unit separator.
func HookIdentity(command string, args []string) string {
	if args == nil {
		return command
	}
	return command + "\x1f" + strings.Join(args, "\x1f")
}

func key(kind Kind, path, third string) string {
	return string(kind) + "\x00" + path + "\x00" + third
}

// OpKey identifies what an op edits, like the TypeScript opKey.
func OpKey(op Op) string {
	third := ""
	switch op.Kind {
	case KindJSONSet:
		third = strings.Join(op.Pointer, "/")
	case KindFrontmatter:
		third = op.Key
	case KindJSONHook:
		third = HookIdentity(op.Command, op.Args)
	case KindBlock:
		if len(op.Markers) > 0 {
			third = op.Markers[0][0]
		}
	}
	return key(op.Kind, op.Path, third)
}

// RecordKey identifies what a record edited, like the TypeScript recordKey: the first
// present of pointer, key, command and the first marker.
func RecordKey(r *Record) string {
	third := ""
	switch {
	case r.Pointer != nil:
		third = strings.Join(r.Pointer, "/")
	case r.Key != nil:
		third = *r.Key
	case r.Command != nil:
		third = HookIdentity(*r.Command, r.Args)
	case len(r.Markers) > 0:
		third = r.Markers[0][0]
	}
	return key(r.Kind, r.Path, third)
}
