package hookcmd

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

// ProjectHooksWarning says a project's committed hooks call agi but agi is not on PATH.
type ProjectHooksWarning struct {
	// Settings is the project settings file with the hooks.
	Settings string
	Message  string
}

// CheckProjectHooks looks for project-scope agi hook entries (command ProjectCommand, first
// arg "hook") in <projectDir>/.claude/settings.json. When there are any and lookPath("agi")
// fails it returns a warning naming the file and giving the install command and link; a
// missing file or a resolvable agi gives nil. A nil lookPath is exec.LookPath. RIG-25 wires
// this into `agi doctor`.
func CheckProjectHooks(projectDir string, lookPath func(string) (string, error)) (*ProjectHooksWarning, error) {
	file := filepath.Join(projectDir, ".claude", "settings.json")
	data, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	root, err := jsonc.ParseJSON(file, string(data))
	if err != nil {
		return nil, err
	}
	if !hasAgiHook(root) {
		return nil, nil
	}
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	if _, err := lookPath(ProjectCommand); err == nil {
		return nil, nil
	}
	return &ProjectHooksWarning{
		Settings: file,
		Message: file + " runs " + ProjectCommand + " hooks but " + ProjectCommand + " is not on PATH, so guarded tool calls are blocked. Install it with: " +
			InstallCommand + " (" + InstallURL + ")",
	}, nil
}

func member(v *jsonc.Value, key string) *jsonc.Value {
	if v == nil || v.Kind != jsonc.Object {
		return nil
	}
	for _, m := range v.Members {
		if m.Key == key {
			return m.Value
		}
	}
	return nil
}

// hasAgiHook reports whether any hooks.<event>[].hooks[] entry is `agi hook ...`.
func hasAgiHook(root *jsonc.Value) bool {
	hooks := member(root, "hooks")
	if hooks == nil || hooks.Kind != jsonc.Object {
		return false
	}
	for _, ev := range hooks.Members {
		if ev.Value.Kind != jsonc.Array {
			continue
		}
		for _, group := range ev.Value.Items {
			list := member(group, "hooks")
			if list == nil || list.Kind != jsonc.Array {
				continue
			}
			for _, entry := range list.Items {
				cmd, args := member(entry, "command"), member(entry, "args")
				if cmd == nil || cmd.Kind != jsonc.String || cmd.Str != ProjectCommand {
					continue
				}
				if args != nil && args.Kind == jsonc.Array && len(args.Items) > 0 &&
					args.Items[0].Kind == jsonc.String && args.Items[0].Str == "hook" {
					return true
				}
			}
		}
	}
	return false
}
