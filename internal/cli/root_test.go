package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/version"
)

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Execute(args, &out, &errb)
	return code, out.String(), errb.String()
}

func TestHelpListsCommands(t *testing.T) {
	code, out, _ := run("--help")
	if code != ExitOK {
		t.Fatalf("code = %d", code)
	}
	lines := strings.Split(out, "\n")
	for _, name := range []string{
		"catalog", "config", "delegate", "doctor", "fix-claude-code", "hook",
		"install", "self-update", "status", "statusline", "uninstall",
	} {
		found := false
		for _, line := range lines {
			if strings.HasPrefix(line, "  "+name) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("help has no line for %q:\n%s", name, out)
		}
	}
	for name, suffix := range map[string]string{
		"install":     "(aliases: apply, i)",
		"self-update": "(aliases: update, u)",
	} {
		found := false
		for _, line := range lines {
			if strings.HasPrefix(line, "  "+name) {
				found = true
				if !strings.HasSuffix(line, suffix) {
					t.Errorf("%s line = %q, want suffix %q", name, line, suffix)
				}
			}
		}
		if !found {
			t.Errorf("help has no line for %q:\n%s", name, out)
		}
	}
	for _, line := range lines {
		if strings.HasPrefix(line, "  help ") {
			t.Errorf("help lists the removed help command: %q", line)
		}
	}
}

func TestHelpFlags(t *testing.T) {
	for _, flag := range []string{"-h", "--help"} {
		if code, _, _ := run(flag); code != ExitOK {
			t.Errorf("%s: code = %d", flag, code)
		}
	}
}

func TestNoArgsShowsHelpOnStderr(t *testing.T) {
	code, out, errs := run()
	if code != ExitUsage {
		t.Errorf("code = %d", code)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	for _, want := range []string{"Usage:", "no terminal for the TUI"} {
		if !strings.Contains(errs, want) {
			t.Errorf("stderr missing %q:\n%s", want, errs)
		}
	}
}

func TestVersionFlags(t *testing.T) {
	for _, flag := range []string{"-v", "--version"} {
		code, out, _ := run(flag)
		if code != ExitOK || out != version.Version+"\n" {
			t.Errorf("%s: code=%d out=%q", flag, code, out)
		}
	}
}

func TestStubsNotImplemented(t *testing.T) {
	for _, name := range []string{
		"install", "i", "apply", "catalog", "status", "doctor", "config",
		"uninstall", "self-update", "u", "update", "fix-claude-code",
		"delegate", "hook", "statusline",
	} {
		t.Run(name, func(t *testing.T) {
			code, _, errs := run(name)
			if code != ExitFailure || !strings.Contains(errs, "not implemented") {
				t.Errorf("code=%d stderr=%q", code, errs)
			}
		})
	}
}

func TestUsageErrors(t *testing.T) {
	tests := [][]string{
		{"bogus"},
		{"--bogus"},
		{},
		{"catalog", "extra"},
		{"catalog", "--bogus"},
		{"install", "--bogus"},
		{"help"},
		{"help", "bogus"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, _, _ := run(args...)
			if code != ExitUsage {
				t.Errorf("code = %d", code)
			}
		})
	}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		err  error
		want int
	}{
		{nil, 0},
		{ErrCancelled, 130},
		{fmt.Errorf("wrap: %w", context.Canceled), 130},
		{&ExitError{Code: ExitPartial, Err: errors.New("x")}, 3},
		{errors.New("plain"), 1},
	}
	for _, tt := range tests {
		if got := ExitCode(tt.err); got != tt.want {
			t.Errorf("ExitCode(%v) = %d, want %d", tt.err, got, tt.want)
		}
	}
}

func TestConstants(t *testing.T) {
	got := []int{ExitOK, ExitFailure, ExitUsage, ExitPartial, ExitNested, ExitCancelled}
	want := []int{0, 1, 2, 3, 4, 130}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("constant %d = %d, want %d", i, got[i], want[i])
		}
	}
}
