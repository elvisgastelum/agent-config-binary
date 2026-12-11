// Command agi-hook-shim is the Windows hook launcher. Windows install channels install it as
// <data dir>/bin/agi.exe, and it runs the agi.exe named in the file agi.target beside its own
// executable, forwarding arguments, standard streams and the exit code.
//
// The target file holds one absolute path, with an optional UTF-8 BOM and one optional trailing
// \n or \r\n. The Windows install channels and self-update write it (RIG-65 self-update uses
// hookcmd.ShimTargetContent); agi apply never does. Any failure to find or start agi prints one
// fixed line and exits 2, the code Claude Code treats as a block.
//
// The constants and parseTarget are duplicated from internal/hookcmd so the launcher imports
// only the standard library; main_test.go pins them to hookcmd.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	targetName = "agi.target"
	shimEnv    = "AGI_HOOK_SHIM"
	notFound   = "agi: not found; install it from Git Bash with: git clone https://github.com/elvisgastelum/agent-config && cd agent-config && make install (https://github.com/elvisgastelum/agent-config#install)"
	reentered  = "agi: hook shim re-entered itself; check that agi.target does not name the hook shim"
)

func main() {
	// Ctrl+C reaches the whole console group; the child decides and its exit code is forwarded.
	signal.Ignore(os.Interrupt)
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, notFound)
		os.Exit(2)
	}
	os.Exit(run(exe, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run starts the agi named beside exe and returns the exit code to use. It never prints the
// target file's content or an error text.
func run(exe string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if os.Getenv(shimEnv) != "" {
		fmt.Fprintln(stderr, reentered)
		return 2
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(exe), targetName))
	if err != nil {
		fmt.Fprintln(stderr, notFound)
		return 2
	}
	target, err := parseTarget(data)
	if err != nil {
		fmt.Fprintln(stderr, notFound)
		return 2
	}
	ti, err := os.Stat(target)
	if err != nil || ti.IsDir() {
		fmt.Fprintln(stderr, notFound)
		return 2
	}
	if si, err := os.Stat(exe); err == nil && os.SameFile(si, ti) {
		fmt.Fprintln(stderr, reentered)
		return 2
	}
	cmd := exec.Command(target, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	cmd.Env = append(os.Environ(), shimEnv+"=1")
	err = cmd.Run()
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code
		}
		return 2
	}
	fmt.Fprintln(stderr, notFound)
	return 2
}

// parseTarget reads the agi path from the target file: it strips a leading UTF-8 BOM and one
// trailing line break, and rejects an empty file, more than one line and a relative path.
func parseTarget(data []byte) (string, error) {
	s := strings.TrimPrefix(string(data), "\ufeff")
	if t, ok := strings.CutSuffix(s, "\r\n"); ok {
		s = t
	} else {
		s = strings.TrimSuffix(s, "\n")
	}
	if s == "" {
		return "", errors.New("shim target is empty")
	}
	if strings.ContainsAny(s, "\r\n") {
		return "", errors.New("shim target has more than one line")
	}
	if !isAbs(s) {
		return "", errors.New("shim target is not an absolute path")
	}
	return s, nil
}

// isAbs reports whether s is absolute on the host: a leading / off Windows, a drive path
// (C:\ or C:/) or a UNC path (\\server\share\...) on Windows.
func isAbs(s string) bool {
	if runtime.GOOS != "windows" {
		return strings.HasPrefix(s, "/")
	}
	if len(s) >= 3 && (s[1] == ':') && (s[2] == '\\' || s[2] == '/') {
		c := s[0] | 0x20
		return c >= 'a' && c <= 'z'
	}
	if strings.HasPrefix(s, `\\`) {
		server, rest, ok := strings.Cut(s[2:], `\`)
		share, _, _ := strings.Cut(rest, `\`)
		return ok && server != "" && share != ""
	}
	return false
}
