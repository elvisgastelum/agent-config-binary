package macfix_test

import (
	"time"

	"github.com/elvisgastelum/agent-config/internal/macfix"
)

const fakeBinary = "fake/bin/claude"

// call is one command the fake Mac was asked to run.
type call struct {
	cmd     string
	args    []string
	input   *string
	timeout time.Duration
}

// scenario scripts a fake Mac. healedBy is already, xattr, killall or never.
type scenario struct {
	team        string
	quarantined bool
	healedBy    string
	sudoOk      bool
}

type fakeSystem struct {
	calls []call
	run   func(cmd string, args []string, opts macfix.RunOptions) macfix.RunResult
}

func (f *fakeSystem) Run(cmd string, args []string, opts macfix.RunOptions) macfix.RunResult {
	f.calls = append(f.calls, call{cmd, args, opts.Input, opts.Timeout})
	return f.run(cmd, args, opts)
}
func (f *fakeSystem) IsFile(path string) bool              { return path == fakeBinary }
func (f *fakeSystem) Realpath(path string) (string, error) { return path, nil }
func (f *fakeSystem) Home() string                         { return "home/user" }
func (f *fakeSystem) Env(string) (string, bool)            { return "", false }
func (f *fakeSystem) Sleep(time.Duration)                  {}

func statusPtr(n int) *int { return &n }

// fakeMac is a scripted Mac: launching hangs until the action named in healedBy happens.
func fakeMac(s scenario) *fakeSystem {
	quarantined := s.quarantined
	healed := s.healedBy == "already"
	team := s.team
	if team == "" {
		team = "Q6L2SF6YDW"
	}
	ok := func(stdout, stderr string) macfix.RunResult {
		return macfix.RunResult{Status: statusPtr(0), Stdout: stdout, Stderr: stderr}
	}
	f := &fakeSystem{}
	f.run = func(cmd string, args []string, _ macfix.RunOptions) macfix.RunResult {
		switch {
		case cmd == "zsh":
			return ok(fakeBinary+"\n", "")
		case cmd == "codesign" && args[0] == "-dv":
			return ok("", "Identifier=com.anthropic.claude-code\nTeamIdentifier="+team+"\n")
		case cmd == "codesign":
			return ok("", "")
		case cmd == "pgrep":
			return ok("505\n", "")
		case cmd == "ps":
			return ok(" 03-15:00:23\n", "")
		case cmd == "xattr" && args[0] == "-d":
			quarantined = false
			if s.healedBy == "xattr" {
				healed = true
			}
			return ok("", "")
		case cmd == "xattr":
			if quarantined {
				return ok("com.apple.provenance\ncom.apple.quarantine\n", "")
			}
			return ok("com.apple.provenance\n", "")
		case cmd == "sudo":
			if !s.sudoOk {
				return macfix.RunResult{Status: statusPtr(1), Stderr: "sudo: a password is required"}
			}
			if s.healedBy == "killall" {
				healed = true
			}
			return ok("", "")
		case cmd == fakeBinary:
			if healed {
				return ok("2.1.314 (Claude Code)\n", "")
			}
			return macfix.RunResult{TimedOut: true}
		}
		return macfix.RunResult{Status: statusPtr(127), Stderr: "unexpected command " + cmd}
	}
	return f
}

// mutations are the calls that change the Mac: removing the quarantine flag and sudo.
func mutations(f *fakeSystem) []call {
	var out []call
	for _, c := range f.calls {
		if (c.cmd == "xattr" && c.args[0] == "-d") || c.cmd == "sudo" {
			out = append(out, c)
		}
	}
	return out
}

// recorder is a Reporter that keeps every line as "# t", "ok t", "fail t" or "info t".
type recorder struct{ lines []string }

func (r *recorder) Section(t string) { r.lines = append(r.lines, "# "+t) }
func (r *recorder) OK(t string)      { r.lines = append(r.lines, "ok "+t) }
func (r *recorder) Fail(t string)    { r.lines = append(r.lines, "fail "+t) }
func (r *recorder) Info(t string)    { r.lines = append(r.lines, "info "+t) }

func (r *recorder) has(line string) bool {
	for _, l := range r.lines {
		if l == line {
			return true
		}
	}
	return false
}
