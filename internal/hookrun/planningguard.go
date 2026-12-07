package hookrun

import (
	"github.com/elvisgastelum/agent-config/internal/hooks/planningguard"
	"github.com/elvisgastelum/agent-config/internal/paths"
)

func init() {
	Register(planningguard.Name, func(r Request) int {
		return planningguard.Run(r.Stdin, r.Stdout, planningguard.Host{
			Env:     r.Env,
			Environ: paths.FromOS().Environ,
			Getwd:   r.Getwd,
		})
	})
}
