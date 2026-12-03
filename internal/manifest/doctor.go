package manifest

import (
	"fmt"
	"sort"
	"strings"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

// Check is one doctor line.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

// InstalledVersionCheck is doctor's "installed version" check: whether every installed
// record was written by the running version.
func InstalledVersionCheck(installed []*Record, running string) Check {
	others := 0
	seen := map[string]bool{}
	var versions []string
	for _, r := range installed {
		v := "unrecorded"
		if r.Version != nil {
			if *r.Version == running {
				continue
			}
			v = *r.Version
		} else if raw, ok := r.raw["version"]; ok && raw.Kind != jsonc.Null {
			// A non-string version stays raw; it still names the writer's version. Known
			// divergence: it is labelled by its JSON text, where TS prints String(value)
			// (an object as "[object Object]") and keeps 5 and "5" apart.
			v = jsonc.CanonicalJSON(raw)
		}
		others++
		if !seen[v] {
			seen[v] = true
			versions = append(versions, v)
		}
	}
	sort.Strings(versions)
	if others == 0 {
		return Check{Name: "installed version", OK: true, Detail: "all at " + running}
	}
	return Check{
		Name: "installed version",
		Detail: fmt.Sprintf("%d installed by another version (%s); run `agent-config install` to bring them to %s",
			others, strings.Join(versions, ", "), running),
	}
}
