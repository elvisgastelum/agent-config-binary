package admin_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/selfupdate"
	"github.com/elvisgastelum/agent-config/internal/selfupdate/selfupdatetest"
	"github.com/elvisgastelum/agent-config/internal/tui/admin"
	tuiapp "github.com/elvisgastelum/agent-config/internal/tui/app"
	"github.com/elvisgastelum/agent-config/internal/tui/apptest"
)

// useOptions points the update flow at opts for the test.
func useOptions(t *testing.T, opts selfupdate.Options) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("executes a shell-script binary")
	}
	old := admin.UpdateOptions
	t.Cleanup(func() { admin.UpdateOptions = old })
	admin.UpdateOptions = func(*tuiapp.Env) selfupdate.Options { return opts }
}

// openUpdate opens the update entry: it sits two above the last entry.
func openUpdate(h *apptest.Harness) {
	h.WaitFor(menu)
	h.Press("end", "up", "up", "enter")
}

func release(t *testing.T, version string) (selfupdatetest.Install, string) {
	t.Helper()
	inst := selfupdatetest.NewInstall(t, "0.30.0", "stable")
	url := selfupdatetest.Serve(t, selfupdatetest.WriteRelease(t, version, "", false), "")
	return inst, url
}

func TestUpdateInstalls(t *testing.T) {
	inst, url := release(t, "0.31.0")
	useOptions(t, inst.Options(url, "0.30.0"))
	h := apptest.Start(t, apptest.Options{})
	before := h.State()
	openUpdate(h)
	h.WaitFor("Installed: v0.30.0", "Newest:", "v0.31.0", "Update agent-config now?")
	admin.Settle()
	h.Press("y")
	out := h.AfterQuit()
	for _, want := range []string{"Updated to v0.31.0", "Start agent-config again to use the new version."} {
		if !strings.Contains(out, want) {
			t.Errorf("after quit lacks %q:\n%s", want, out)
		}
	}
	if !strings.HasSuffix(out, "Done.\n") || h.Finish().ExitCode() != 0 {
		t.Errorf("did not end with Done. and exit 0:\n%s", out)
	}
	if b, err := os.ReadFile(inst.Exe); err != nil || string(b) != "#!/bin/sh\necho 0.31.0\n" {
		t.Errorf("executable %q, %v", b, err)
	}
	var rec selfupdate.Receipt
	raw, err := os.ReadFile(inst.Receipt)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &rec); err != nil || rec.Version != "0.31.0" {
		t.Errorf("receipt version %q, %v", rec.Version, err)
	}
	h.AssertUnchanged(before)
}

func TestUpdateReapplies(t *testing.T) {
	inst, url := release(t, "0.31.0")
	useOptions(t, inst.Options(url, "0.30.0"))
	var got string
	old := admin.ReapplyCommand
	t.Cleanup(func() { admin.ReapplyCommand = old })
	admin.ReapplyCommand = func(exe string) *exec.Cmd {
		got = exe
		return exec.Command("true")
	}
	h := apptest.Start(t, apptest.Options{Setup: seedInstall})
	before := h.State()
	openUpdate(h)
	h.WaitFor("Update agent-config now?")
	admin.Settle()
	h.Press("y")
	h.WaitFor("Re-apply your saved configuration")
	admin.Settle()
	h.Press("y")
	out := h.AfterQuit()
	if got != inst.Exe {
		t.Errorf("re-apply ran %q, want %q", got, inst.Exe)
	}
	if !strings.Contains(out, "Start agent-config again") || strings.Contains(out, "Re-applying exited") {
		t.Errorf("after quit:\n%s", out)
	}
	h.AssertUnchanged(before)
}

func TestUpdateReapplyFails(t *testing.T) {
	inst, url := release(t, "0.31.0")
	useOptions(t, inst.Options(url, "0.30.0"))
	old := admin.ReapplyCommand
	t.Cleanup(func() { admin.ReapplyCommand = old })
	admin.ReapplyCommand = func(string) *exec.Cmd { return exec.Command("false") }
	h := apptest.Start(t, apptest.Options{Setup: seedInstall})
	before := h.State()
	openUpdate(h)
	h.WaitFor("Update agent-config now?")
	admin.Settle()
	h.Press("y")
	h.WaitFor("Re-apply your saved configuration")
	admin.Settle()
	h.Press("y")
	out := h.AfterQuit()
	if !strings.Contains(out, "Re-applying exited with code 1; run `agent-config install` to retry.") {
		t.Errorf("after quit:\n%s", out)
	}
	h.AssertUnchanged(before)
}

func TestUpdateDeclined(t *testing.T) {
	for _, key := range []string{"n", "esc"} {
		t.Run(key, func(t *testing.T) {
			inst, url := release(t, "0.31.0")
			useOptions(t, inst.Options(url, "0.30.0"))
			h := apptest.Start(t, apptest.Options{})
			state := h.State()
			before := tree(t, inst.Dir)
			openUpdate(h)
			h.WaitFor("Update agent-config now?")
			admin.Settle()
			h.Press(key)
			h.WaitFor(menu)
			h.Press("ctrl+c")
			out := h.AfterQuit()
			if strings.Contains(out, "Updated") || strings.Contains(out, "Start agent-config") {
				t.Errorf("declining reported results:\n%s", out)
			}
			if b, _ := os.ReadFile(inst.Exe); string(b) != selfupdatetest.OldBinary {
				t.Errorf("executable changed: %q", b)
			}
			after := tree(t, inst.Dir)
			for p, sum := range before {
				if after[p] != sum {
					t.Errorf("%s changed", p)
				}
			}
			if len(after) != len(before) {
				t.Errorf("files changed: %d before, %d after", len(before), len(after))
			}
			h.AssertUnchanged(state)
		})
	}
}

func TestUpdateUpToDate(t *testing.T) {
	inst, url := release(t, "0.30.0")
	useOptions(t, inst.Options(url, "0.30.0"))
	h := apptest.Start(t, apptest.Options{})
	before := h.State()
	openUpdate(h)
	h.WaitFor("up to date")
	h.Press("esc")
	exitApp(h)
	if out := h.AfterQuit(); !strings.Contains(out, "up to date: v0.30.0") {
		t.Errorf("after quit:\n%s", out)
	}
	h.AssertUnchanged(before)
}

func TestUpdateCannotUpdateItself(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agi")
	if err := os.WriteFile(exe, []byte(selfupdatetest.OldBinary), 0o755); err != nil {
		t.Fatal(err)
	}
	_, url := release(t, "0.31.0")
	useOptions(t, selfupdatetest.WithTestVerifier(selfupdate.Options{Executable: exe, Current: "0.30.0", BaseURL: url}))
	h := apptest.Start(t, apptest.Options{})
	before := h.State()
	openUpdate(h)
	h.WaitFor("This copy cannot update itself")
	h.Press("enter")
	exitApp(h)
	if out := h.AfterQuit(); !strings.Contains(out, "cannot update:") {
		t.Errorf("after quit:\n%s", out)
	}
	h.AssertUnchanged(before)
}

func TestUpdateCtrlC(t *testing.T) {
	inst, url := release(t, "0.31.0")
	useOptions(t, inst.Options(url, "0.30.0"))
	h := apptest.Start(t, apptest.Options{})
	before := h.State()
	openUpdate(h)
	h.WaitFor("Update agent-config now?")
	admin.Settle()
	h.Press("ctrl+c")
	m := h.Finish()
	if m.ExitCode() != 130 {
		t.Errorf("exit code %d, want 130", m.ExitCode())
	}
	if b, _ := os.ReadFile(inst.Exe); string(b) != selfupdatetest.OldBinary {
		t.Errorf("executable changed: %q", b)
	}
	h.AssertUnchanged(before)
}

func TestUpdateCloseWaitsAndIsSafe(t *testing.T) {
	// Close with nothing running does not block, twice.
	f := admin.UpdateFlow(&tuiapp.Env{}).(tuiapp.Closer)
	f.Close()
	f.Close()
}

// slowFirst serves the release through a handler that stalls the first request.
func TestUpdateStaleCheckIgnored(t *testing.T) {
	inst, url := release(t, "0.31.0")
	// The first check goes to a server that answers late with an up-to-date release; the second
	// goes to the real one.
	slow := selfupdatetest.Serve(t, selfupdatetest.WriteRelease(t, "0.30.0", "", false), "")
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		http.Redirect(w, r, slow+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(proxy.Close)
	first := true
	old := admin.UpdateOptions
	t.Cleanup(func() { admin.UpdateOptions = old })
	if runtime.GOOS == "windows" {
		t.Skip("executes a shell-script binary")
	}
	admin.UpdateOptions = func(*tuiapp.Env) selfupdate.Options {
		if first {
			first = false
			return inst.Options(proxy.URL, "0.30.0")
		}
		return inst.Options(url, "0.30.0")
	}
	h := apptest.Start(t, apptest.Options{})
	before := h.State()
	openUpdate(h)
	h.WaitFor("Checking for a new version")
	h.Press("esc")
	h.WaitFor(menu)
	h.Press("end", "up", "up", "enter")
	h.WaitFor("Update agent-config now?", "v0.31.0")
	time.Sleep(500 * time.Millisecond) // the first check has answered by now
	admin.Settle()
	h.Press("n")
	h.WaitFor(menu)
	h.Press("ctrl+c")
	out := h.AfterQuit()
	if strings.Contains(out, "up to date") {
		t.Errorf("the stale check was acted on:\n%s", out)
	}
	h.AssertUnchanged(before)
}
