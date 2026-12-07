package hookrun

import "github.com/elvisgastelum/agent-config/internal/hooks/commitguard"

func init() {
	Register(commitguard.Name, func(r Request) int {
		return commitguard.Run(r.Stdin, r.Stdout)
	})
}
