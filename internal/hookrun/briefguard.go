package hookrun

import "github.com/elvisgastelum/agent-config/internal/hooks/briefguard"

func init() {
	Register(briefguard.Name, func(r Request) int {
		return briefguard.Run(r.Stdin, r.Stdout, r.Env)
	})
}
