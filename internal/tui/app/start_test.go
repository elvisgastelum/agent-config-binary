package tuiapp_test

import (
	"testing"

	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
)

// startOn turns the start flow registered below on for one test.
var startOn bool

func init() {
	tuiapp.RegisterStartFlow(func(*tuiapp.Env) tuiapp.Flow {
		if !startOn {
			return nil
		}
		return tuiapp.TextFlow{Title: "Start banner", Lines: []string{"press esc"}}
	})
}

func TestStartFlowOpensBeforeTheMenu(t *testing.T) {
	startOn = true
	t.Cleanup(func() { startOn = false })
	h := apptest.Start(t, apptest.Options{})
	h.WaitFor("Start banner")
	h.Press("esc")
	h.WaitFor("What do you want to do?")
	h.Press("ctrl+c")
	if m := h.Finish(); m.ExitCode() != tuiapp.ExitCancelled {
		t.Fatalf("exit code %d", m.ExitCode())
	}
}

func TestStandaloneSkipsTheStartFlow(t *testing.T) {
	startOn = true
	t.Cleanup(func() { startOn = false })
	h := apptest.Start(t, apptest.Options{Start: func(*tuiapp.Env) tuiapp.Flow {
		return tuiapp.TextFlow{Title: "Standalone view", Lines: []string{"x"}}
	}})
	h.WaitFor("Standalone view")
	h.Press("esc")
	if m := h.Finish(); m.ExitCode() != tuiapp.ExitOK {
		t.Fatalf("exit code %d", m.ExitCode())
	}
}
