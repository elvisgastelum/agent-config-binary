//go:build windows

package selfupdate

import (
	"bufio"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/hookcmd"
)

// TestWinSwapHelperProcess is the process the swap test runs from the exe it replaces. It
// returns at once unless its first argument after the flags is helperArg, then blocks until
// stdin closes.
func TestWinSwapHelperProcess(t *testing.T) {
	if args := flag.Args(); len(args) == 0 || args[0] != helperArg {
		return
	}
	// Tell the test the copy is running before it renames it.
	_, _ = os.Stdout.WriteString(helperReady + "\n")
	buf := make([]byte, 1)
	for {
		if _, err := os.Stdin.Read(buf); err != nil {
			break
		}
	}
	os.Exit(0)
}

// helperArg makes a copy of the test binary run TestWinSwapHelperProcess as the helper.
const helperArg = "agi-winswap-helper"

// helperReady is the line the helper prints once it runs.
const helperReady = "agi-winswap-helper-ready"

func TestWindowsSwapRunningExe(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Skipf("no test binary: %v", err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Skipf("cannot read the test binary: %v", err)
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "agi.exe")
	newBin := filepath.Join(dir, "next.exe")
	target := filepath.Join(dir, "agi.target")
	newData := append(append([]byte{}, data...), 0)
	for p, d := range map[string][]byte{exe: data, newBin: newData} {
		if err := os.WriteFile(p, d, 0o755); err != nil {
			t.Skipf("cannot copy the test binary: %v", err)
		}
	}
	if err := os.WriteFile(target, []byte(hookcmd.ShimTargetContent(exe)), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(exe, "-test.run=^TestWinSwapHelperProcess$", "--", helperArg)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Skipf("cannot start the copy: %v", err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = stdin.Close()
			_ = cmd.Wait()
		}
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != helperReady {
		t.Fatalf("helper did not start: %q, %v", line, err)
	}

	backup := exe + ".old"
	if err := windowsSwap(osFS{}, exe, newBin, backup, target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(exe)
	if err != nil || string(got) != string(newData) {
		t.Fatalf("exe not replaced: %v", err)
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(backup); err == nil {
		t.Fatal("removed the backup of a running binary")
	}
	tdata, _ := os.ReadFile(target)
	if string(tdata) != hookcmd.ShimTargetContent(exe) {
		t.Fatalf("target = %q", tdata)
	}

	_ = stdin.Close()
	_ = cmd.Wait()
	waited = true
	if err := cleanupAfterUpdate(osFS{}, exe, target, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(backup); err == nil {
		t.Fatal("backup left behind")
	}
}
