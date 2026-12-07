package hookrun

import "github.com/elvisgastelum/agent-config/internal/hooks/readguard"

func init() {
	Register(readguard.Name, func(r Request) int {
		return readguard.Run(r.Stdin, r.Stdout, r.Env, r.Getwd)
	})
}
