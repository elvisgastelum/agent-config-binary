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

func TestHelpIsTheRootUsageEverywhere(t *testing.T) {
	want := helpText() + "\n"
	if !strings.HasPrefix(want, "agent-config "+version.Version+"\n") || !strings.Contains(want, "Exit codes: 0 ok") {
		t.Fatalf("help text:\n%s", want)
	}
	for _, args := range [][]string{
		{"--help"}, {"-h"}, {"install", "--help"}, {"apply", "--help"}, {"i", "-h"},
		{"uninstall", "--help"}, {"catalog", "--help"}, {"status", "--help"}, {"doctor", "--help"},
		{"config", "--help"}, {"delegate", "--help"}, {"self-update", "--help"},
		{"update", "--help"}, {"u", "--help"}, {"fix-claude-code", "--help"},
	} {
		code, out, errs := run(args...)
		if code != ExitOK || out != want || errs != "" {
			t.Errorf("%v: code=%d stderr=%q stdout differs=%v", args, code, errs, out != want)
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
	if want := helpText() + "\n\nerror: no terminal for the TUI; pass a command.\n"; errs != want {
		t.Errorf("stderr = %q", errs)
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
		"self-update", "u", "update", "fix-claude-code",
		"delegate", "statusline",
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
