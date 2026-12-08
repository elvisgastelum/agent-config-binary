package admin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/manifest"
	"github.com/elvisgastelum/agent-config/internal/startup"
	"github.com/elvisgastelum/agent-config/internal/tui/admin"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
)

func TestUpdateShowsReapplyWarning(t *testing.T) {
	inst, url := release(t, "0.31.0")
	opts := inst.Options(url, "0.30.0")
	useOptions(t, opts)

	// A Go-era manifest makes the start-up re-apply get requested.
	ver := "0.30.0"
	m := &manifest.Manifest{Records: []*manifest.Record{
		{Kind: manifest.KindFile, Runtime: "claude", Component: "c", Path: "/p", Label: "l", Version: &ver},
	}}
	if err := manifest.Save(opts.Env.StatePaths().Manifest, m); err != nil {
		t.Fatal(err)
	}

	// A directory at the marker path makes writing the marker fail.
	if err := os.MkdirAll(filepath.Dir(startup.MarkerPath(*opts.Env)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(startup.MarkerPath(*opts.Env), 0o755); err != nil {
		t.Fatal(err)
	}

	old := admin.ReapplyCommand
	t.Cleanup(func() { admin.ReapplyCommand = old })
	admin.ReapplyCommand = func(string) *exec.Cmd { return exec.Command("true") }

	h := apptest.Start(t, apptest.Options{Setup: seedInstall})
	before := h.State()
	openUpdate(h)
	h.WaitFor("Update agent-config now?")
	admin.Settle()
	h.Press("y")
	h.WaitFor("warning: could not record the start-up re-apply", "Re-apply your saved configuration")
	admin.Settle()
	h.Press("n")
	out := h.AfterQuit()
	for _, want := range []string{
		"warning: could not record the start-up re-apply",
		"run `agent-config install` to re-apply your configuration",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("after quit lacks %q:\n%s", want, out)
		}
	}
	h.AssertUnchanged(before)
}
