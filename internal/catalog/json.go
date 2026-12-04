package catalog

import (
	"strconv"

	"github.com/elvisgastelum/agent-config/internal/config"
	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

// JSON is the data of `catalog --json` for the registered items: files returns how many
// manifest records an entry key has. The CLI prints jsonc.MarshalIndent(v, "  ") + "\n".
func JSON(cfg config.Config, files func(entryKey string) int) *jsonc.Value {
	return jsonFor(Items(), cfg, files)
}

func jsonFor(items []Item, cfg config.Config, files func(string) int) *jsonc.Value {
	list := []*jsonc.Value{}
	for _, it := range items {
		entries := []*jsonc.Value{}
		for _, e := range cfg.Catalog {
			if e.Item != it.ID {
				continue
			}
			members := []jsonc.Member{{Key: "item", Value: jsonc.NewString(e.Item)}}
			if e.Project != "" {
				members = append(members, jsonc.Member{Key: "project", Value: jsonc.NewString(e.Project)})
			}
			runtimes := []*jsonc.Value{}
			for _, r := range e.Runtimes {
				runtimes = append(runtimes, jsonc.NewString(string(r)))
			}
			settings := []jsonc.Member{}
			for _, s := range e.Settings {
				settings = append(settings, jsonc.Member{Key: s.Key, Value: jsonc.NewString(s.Value)})
			}
			scope := "user"
			if e.Project != "" {
				scope = "project"
			}
			members = append(members,
				jsonc.Member{Key: "runtimes", Value: jsonc.NewArray(runtimes...)},
				jsonc.Member{Key: "settings", Value: jsonc.NewObject(settings...)},
				jsonc.Member{Key: "scope", Value: jsonc.NewString(scope)},
				jsonc.Member{Key: "files", Value: jsonc.NewNumber(strconv.Itoa(files(EntryKey(e.Item, e.Project))))},
			)
			entries = append(entries, jsonc.NewObject(members...))
		}
		list = append(list, jsonc.NewObject(
			jsonc.Member{Key: "id", Value: jsonc.NewString(it.ID)},
			jsonc.Member{Key: "title", Value: jsonc.NewString(it.Title)},
			jsonc.Member{Key: "description", Value: jsonc.NewString(it.Description)},
			jsonc.Member{Key: "entries", Value: jsonc.NewArray(entries...)},
		))
	}
	return jsonc.NewObject(jsonc.Member{Key: "items", Value: jsonc.NewArray(list...)})
}
