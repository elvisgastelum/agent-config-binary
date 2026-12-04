package cli

import (
	"bytes"
	"context"
	"encoding/json"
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
	contentEnv(t)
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
	for _, name := range []string{"self-update", "u", "update", "statusline"} {
		t.Run(name, func(t *testing.T) {
			contentEnv(t)
			code, _, errs := run(name)
			if code != ExitFailure || !strings.Contains(errs, "not implemented") {
				t.Errorf("code=%d stderr=%q", code, errs)
			}
		})
	}
	for _, args := range [][]string{
		{"delegate", "read", "task"}, {"fix-claude-code", "diagnose"}, {"fix-claude-code", "remote", "h", "fix"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			contentEnv(t)
			t.Setenv("AGENT_CONFIG_DELEGATED", "")
			t.Setenv("MODEL_LADDER_DELEGATED", "")
			code, _, errs := run(args...)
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
		{"catalog", "--bogus"},
		{"install", "--bogus"},
		{"help"},
		{"help", "bogus"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			contentEnv(t)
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

const usageTail = "Run agent-config --help for usage.\n"

func TestUsageErrorsExpand(t *testing.T) {
	ambiguous := "error: Option '--model' argument is ambiguous.\nDid you forget to specify the option argument for '--model'?\nTo specify an option argument starting with a dash use '--model=-XYZ'.\n" + parseArgsHint + "\n" + usageTail
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"status", "--tier", "fast"}, "error: --tier only applies to delegate\n" + usageTail},
		{[]string{"install", "--binary", "x"}, "error: --binary only applies to fix-claude-code\n" + usageTail},
		{[]string{"delegate", "read", "--yes", "task"}, "error: --yes does not apply to delegate\n" + usageTail},
		{[]string{"frobnicate", "--tier", "x"}, "error: --tier only applies to delegate\n" + usageTail},
		{[]string{"frobnicate"}, "error: unknown command \"frobnicate\"\n" + usageTail},
		{[]string{"help"}, "error: unknown command \"help\"\n" + usageTail},
		{[]string{"status", "--model", "-x"}, ambiguous},
		{[]string{"catalog", "--json=1"}, "error: Option '--json' does not take an argument\n" + parseArgsHint + "\n" + usageTail},
		{[]string{"delegate"}, "error: delegate expects one of read, explore, research, design, ux, edit, review\n" + usageTail},
		{[]string{"delegate", "read", "--tier", "x", "t"}, "error: unknown tier \"x\"\n" + usageTail},
		{[]string{"delegate", "read", "--verify", "ls", "t"}, "error: --verify only applies to delegate edit\n" + usageTail},
		{[]string{"delegate", "edit", "--verify", " ", "t"}, "error: --verify expects one single-line command\n" + usageTail},
		{[]string{"fix-claude-code", "--json"}, "error: --json does not apply to fix-claude-code\n" + usageTail},
		{[]string{"fix-claude-code", "--yes"}, "error: --yes does not apply to fix-claude-code\n" + usageTail},
		{[]string{"fix-claude-code", "remote"}, "error: remote needs a host (an ssh alias or user@host)\n" + usageTail},
		{[]string{"fix-claude-code", "remote", "h", "bogus"}, "error: remote <host> takes diagnose or fix\n" + usageTail},
		{[]string{"fix-claude-code", "bogus"}, "error: fix-claude-code expects diagnose, fix or remote <host>\n" + usageTail},
		{[]string{"fix-claude-code", "diagnose", "x"}, "error: unexpected argument \"x\"\n" + usageTail},
		{[]string{"fix-claude-code", "--tier", "x"}, "error: --tier only applies to delegate\n" + usageTail},
		{[]string{"fix-claude-code", "--timeout", "0", "diagnose"}, "error: --timeout expects a positive number of seconds\n" + usageTail},
		{[]string{"fix-claude-code", "--password-stdin", "--password-file", "f"}, "error: use either --password-stdin or --password-file, not both\n" + usageTail},
		{[]string{"fix-claude-code"}, "error: no terminal for the picker; pass diagnose, fix or remote <host> to fix-claude-code\n" + usageTail},
		{[]string{"uninstall", "--url", "x"}, "error: --url only applies to install (or apply) <item>\n" + usageTail},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			contentEnv(t)
			t.Setenv("AGENT_CONFIG_DELEGATED", "")
			t.Setenv("MODEL_LADDER_DELEGATED", "")
			code, out, errs := run(c.args...)
			if code != ExitUsage || out != "" || errs != c.want {
				t.Errorf("code=%d stdout=%q stderr=%q\nwant %q", code, out, errs, c.want)
			}
		})
	}
}

func TestDelegateNested(t *testing.T) {
	for _, env := range []string{"AGENT_CONFIG_DELEGATED", "MODEL_LADDER_DELEGATED"} {
		contentEnv(t)
		t.Setenv("AGENT_CONFIG_DELEGATED", "")
		t.Setenv("MODEL_LADDER_DELEGATED", "")
		t.Setenv(env, "1")
		code, out, errs := run("delegate", "read", "task")
		want := "error: agent-config delegate cannot run inside an agent it started (no nested delegation).\n" +
			"  fix: answer with what you have, or reply STATUS: escalate so the caller climbs a rung.\n"
		if code != ExitNested || out != "" || errs != want {
			t.Errorf("%s: code=%d stdout=%q stderr=%q", env, code, out, errs)
		}
	}
}

func TestVersionBeatsHelpOnly(t *testing.T) {
	contentEnv(t)
	code, out, errs := run("install", "--help", "-v")
	if code != ExitOK || out != version.Version+"\n" || errs != "" {
		t.Errorf("--help -v: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	code, out, errs = run("install", "-h", "--json")
	if code != ExitOK || out != helpText()+"\n" || errs != "" {
		t.Errorf("-h --json: code=%d stderr=%q", code, errs)
	}
	code, out, errs = run("status", "--version", "--json")
	if code != ExitOK || out != "{\n  \"version\": \""+version.Version+"\"\n}\n" || errs != "" {
		t.Errorf("status --version --json: code=%d stdout=%q stderr=%q", code, out, errs)
	}
}

func TestExtraPositionalsIgnored(t *testing.T) {
	contentEnv(t)
	if code, _, errs := run("status", "extra"); code != ExitOK {
		t.Errorf("code=%d stderr=%q", code, errs)
	}
}

// Ported from cli.test.ts: usage errors exit 2.
func TestUnknownCommandExits2(t *testing.T) {
	contentEnv(t)
	if code, _, _ := run("frobnicate"); code != ExitUsage {
		t.Errorf("code = %d", code)
	}
}

func TestCommandAfterDoubleDash(t *testing.T) {
	contentEnv(t)
	t.Setenv("AGENT_CONFIG_DELEGATED", "")
	t.Setenv("MODEL_LADDER_DELEGATED", "")
	if code, _, errs := run("--", "status"); code != ExitOK {
		t.Errorf("-- status: code=%d stderr=%q", code, errs)
	}
	code, out, errs := run("--json", "--", "doctor")
	var doc map[string]any
	if code == ExitUsage || json.Unmarshal([]byte(out), &doc) != nil || doc["checks"] == nil {
		t.Errorf("--json -- doctor: code=%d stdout=%q stderr=%q", code, out, errs)
	}
	code, _, errs = run("--", "delegate")
	if want := "error: delegate expects one of read, explore, research, design, ux, edit, review\n" + usageTail; code != ExitUsage || errs != want {
		t.Errorf("-- delegate: code=%d stderr=%q", code, errs)
	}
	code, _, errs = run("--", "frobnicate")
	if want := "error: unknown command \"frobnicate\"\n" + usageTail; code != ExitUsage || errs != want {
		t.Errorf("-- frobnicate: code=%d stderr=%q", code, errs)
	}
}

// Ported from cli.test.ts: help names the plan store fallback.
func TestHelpNamesPlanStoreFallback(t *testing.T) {
	code, out, _ := run("--help")
	if code != ExitOK || !strings.Contains(out, "Kaneo or .plans store tickets") {
		t.Errorf("code=%d out=%q", code, out)
	}
}

func TestHelpStandInIsAnUnknownCommand(t *testing.T) {
	contentEnv(t)
	for _, args := range [][]string{{"no-help"}, {"--", "no-help"}} {
		code, out, errs := run(args...)
		if code != ExitUsage || out != "" || errs != "error: unknown command \"no-help\"\nRun agent-config --help for usage.\n" {
			t.Errorf("%v: code=%d stdout=%q stderr=%q", args, code, out, errs)
		}
	}
	code, _, errs := run("no-help", "--tier", "x")
	if code != ExitUsage || !strings.HasPrefix(errs, "error: --tier only applies to delegate\n") {
		t.Errorf("no-help --tier: code=%d stderr=%q", code, errs)
	}
}
