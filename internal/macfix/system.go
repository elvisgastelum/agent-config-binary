package macfix

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// waitDelay bounds how long a killed command's grandchildren may hold its output pipes open.
const waitDelay = 2 * time.Second

// RealSystem runs real commands and reads the environment captured in Paths. A child inherits
// this process's environment unchanged: the password only ever reaches a child through
// RunOptions.Input.
type RealSystem struct {
	Paths paths.Paths
}

// Run runs cmd and captures its output, killing it after opts.Timeout.
func (RealSystem) Run(cmd string, args []string, opts RunOptions) RunResult {
	ctx, cancel := context.Background(), context.CancelFunc(func() {})
	if opts.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
	}
	defer cancel()
	c := exec.CommandContext(ctx, cmd, args...)
	c.WaitDelay = waitDelay
	if opts.Input != nil {
		c.Stdin = strings.NewReader(*opts.Input)
	}
	var stdout, stderr strings.Builder
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	return RunResult{
		Status:   exitStatus(c, err),
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded),
	}
}

// exitStatus is the exit code, or nil when the command did not exit on its own.
func exitStatus(c *exec.Cmd, err error) *int {
	if c.ProcessState == nil {
		return nil
	}
	code := c.ProcessState.ExitCode()
	if code < 0 {
		return nil
	}
	if err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) && !errors.Is(err, exec.ErrWaitDelay) {
			return nil
		}
	}
	return &code
}

// IsFile reports whether path is a regular file, following symlinks.
func (RealSystem) IsFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// Realpath resolves path to an absolute path without symlinks.
func (RealSystem) Realpath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// Home is the user's home directory.
func (s RealSystem) Home() string { return s.Paths.Home() }

// Env reads an environment variable; an empty one counts as unset.
func (s RealSystem) Env(name string) (string, bool) {
	v := s.Paths.Var(name)
	return v, v != ""
}

// Sleep waits d.
func (RealSystem) Sleep(d time.Duration) { time.Sleep(d) }

// RealSSH runs the ssh on PATH.
type RealSSH struct {
	Stdout, Stderr io.Writer
}

// Probe runs ssh with stdin closed, stdout captured and stderr discarded.
func (RealSSH) Probe(args []string) (RunResult, error) {
	c := exec.Command("ssh", args...)
	var stdout strings.Builder
	c.Stdout = &stdout
	err := c.Run()
	if c.ProcessState == nil {
		return RunResult{}, err
	}
	return RunResult{Status: exitStatus(c, err), Stdout: stdout.String()}, nil
}

// Exec runs ssh with input on stdin and its output passed through.
func (s RealSSH) Exec(args []string, input *string) (RunResult, error) {
	c := exec.Command("ssh", args...)
	if input != nil {
		c.Stdin = strings.NewReader(*input)
	}
	c.Stdout, c.Stderr = s.Stdout, s.Stderr
	err := c.Run()
	if c.ProcessState == nil {
		return RunResult{}, err
	}
	return RunResult{Status: exitStatus(c, err)}, nil
}
