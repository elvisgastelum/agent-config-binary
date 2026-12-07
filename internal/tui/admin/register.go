package admin

import tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"

func init() {
	tuiapp.RegisterFlow("uninstall", UninstallFlow)
	tuiapp.RegisterFlow("self-update", UpdateFlow)
}
