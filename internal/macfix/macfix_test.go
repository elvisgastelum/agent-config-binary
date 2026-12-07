package macfix_test

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/macfix"
)

func wantCode(t *testing.T, got int, err error, want int) {
	t.Helper()
	if err != nil {
		t.Fatalf("RunFix error: %v", err)
	}
	if got != want {
		t.Fatalf("exit code = %d, want %d", got, want)
	}
}

func TestHealthyBinaryChangesNothingEvenInFixMode(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "already", quarantined: true})
	say := &recorder{}
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix}, say)
	wantCode(t, code, err, macfix.ExitHealthy)
	if m := mutations(sys); len(m) != 0 {
		t.Errorf("mutations = %v", m)
	}
	if !say.has("ok launches: 2.1.314 (Claude Code)") {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestDiagnoseNeverChangesAnythingEvenWhenLaunchHangs(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "killall", quarantined: true, sudoOk: true})
	say := &recorder{}
	pw := "pw"
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeDiagnose, Password: &pw}, say)
	wantCode(t, code, err, macfix.ExitFailing)
	if m := mutations(sys); len(m) != 0 {
		t.Errorf("mutations = %v", m)
	}
	if !say.has("info run again with 'fix' to repair") {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestQuarantineRemovalHealsWithoutSudo(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "xattr", quarantined: true, sudoOk: true})
	pw := "pw"
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix, Password: &pw}, &recorder{})
	wantCode(t, code, err, macfix.ExitHealthy)
	m := mutations(sys)
	if len(m) != 1 || m[0].cmd != "xattr" || !reflect.DeepEqual(m[0].args[:2], []string{"-d", "com.apple.quarantine"}) {
		t.Errorf("mutations = %v", m)
	}
}

func TestHungLaunchRestartsSyspolicydPasswordThroughStdinOnly(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "killall", sudoOk: true})
	pw := "hunter2"
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix, Password: &pw}, &recorder{})
	wantCode(t, code, err, macfix.ExitHealthy)
	var sudo []call
	for _, c := range sys.calls {
		if c.cmd == "sudo" {
			sudo = append(sudo, c)
		}
		for _, a := range append([]string{c.cmd}, c.args...) {
			if strings.Contains(a, "hunter2") {
				t.Errorf("password in the arguments of %s %q", c.cmd, c.args)
			}
		}
	}
	if len(sudo) != 1 {
		t.Fatalf("sudo calls = %d", len(sudo))
	}
	if want := []string{"-S", "-p", "", "killall", "syspolicyd"}; !reflect.DeepEqual(sudo[0].args, want) {
		t.Errorf("sudo args = %q", sudo[0].args)
	}
	if sudo[0].input == nil || *sudo[0].input != "hunter2\n" {
		t.Errorf("sudo input = %v", sudo[0].input)
	}
}

func TestQuarantineRemovalThatDoesNotHealFallsThroughToSyspolicyd(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "killall", quarantined: true, sudoOk: true})
	pw := "pw"
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix, Password: &pw}, &recorder{})
	wantCode(t, code, err, macfix.ExitHealthy)
	var cmds []string
	for _, c := range mutations(sys) {
		cmds = append(cmds, c.cmd)
	}
	if !reflect.DeepEqual(cmds, []string{"xattr", "sudo"}) {
		t.Errorf("mutations = %q", cmds)
	}
}

func TestWithoutPasswordSudoRunsNonInteractivelyAndRefusalIsFailing(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "killall"})
	say := &recorder{}
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix}, say)
	wantCode(t, code, err, macfix.ExitFailing)
	m := mutations(sys)
	if len(m) != 1 || !reflect.DeepEqual(m[0].args, []string{"-n", "killall", "syspolicyd"}) || m[0].input != nil {
		t.Errorf("mutations = %v", m)
	}
	found := false
	for _, l := range say.lines {
		found = found || strings.HasPrefix(l, "fail sudo failed")
	}
	if !found {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestNothingHealsGivesFailingWithManualGuidance(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "never", sudoOk: true})
	say := &recorder{}
	pw := "pw"
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix, Password: &pw}, say)
	wantCode(t, code, err, macfix.ExitFailing)
	found := false
	for _, l := range say.lines {
		found = found || strings.Contains(l, "Open Anyway")
	}
	if !found {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestBinaryNotSignedByAnthropicIsRefusedAndUntouched(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "killall", team: "AAAAAAAAAA", quarantined: true, sudoOk: true})
	say := &recorder{}
	pw := "pw"
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix, Password: &pw}, say)
	wantCode(t, code, err, macfix.ExitRefused)
	if m := mutations(sys); len(m) != 0 {
		t.Errorf("mutations = %v", m)
	}
	found := false
	for _, l := range say.lines {
		found = found || strings.Contains(l, "unexpected Team ID 'AAAAAAAAAA'")
	}
	if !found {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestMissingBinaryIsRefused(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "already"})
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeFix, Binary: "does/not/exist"}, &recorder{})
	wantCode(t, code, err, macfix.ExitRefused)
}

func TestLaunchTimeoutIsPassedToTheLaunchTest(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "already"})
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeDiagnose, LaunchTimeoutMs: 1500}, &recorder{})
	wantCode(t, code, err, macfix.ExitHealthy)
	for _, c := range sys.calls {
		if c.cmd == fakeBinary && c.timeout != 1500*time.Millisecond {
			t.Errorf("launch timeout = %v", c.timeout)
		}
	}
	sys = fakeMac(scenario{healedBy: "already"})
	_, _ = macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeDiagnose}, &recorder{})
	for _, c := range sys.calls {
		if c.cmd == fakeBinary && c.timeout != macfix.DefaultLaunchTimeoutMs*time.Millisecond {
			t.Errorf("default launch timeout = %v", c.timeout)
		}
	}
}

func TestLaunchHangMessageUsesTheTimeout(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "never"})
	say := &recorder{}
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeDiagnose, LaunchTimeoutMs: 1500}, say)
	wantCode(t, code, err, macfix.ExitFailing)
	if !say.has("fail launch hung for 1.5s and was killed") {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestNonTimeoutFailureWithoutStatusPrintsNull(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "never"})
	inner := sys.run
	sys.run = func(cmd string, args []string, o macfix.RunOptions) macfix.RunResult {
		if cmd == fakeBinary {
			return macfix.RunResult{Stderr: " killed by signal \n"}
		}
		return inner(cmd, args, o)
	}
	say := &recorder{}
	code, err := macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeDiagnose}, say)
	wantCode(t, code, err, macfix.ExitFailing)
	if !say.has("fail launch exited null: killed by signal") {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestNonZeroLaunchFallsBackToStdout(t *testing.T) {
	sys := fakeMac(scenario{healedBy: "never"})
	inner := sys.run
	sys.run = func(cmd string, args []string, o macfix.RunOptions) macfix.RunResult {
		if cmd == fakeBinary {
			return macfix.RunResult{Status: statusPtr(3), Stdout: "boom\n"}
		}
		return inner(cmd, args, o)
	}
	say := &recorder{}
	_, _ = macfix.RunFix(sys, macfix.Options{Mode: macfix.ModeDiagnose}, say)
	if !say.has("fail launch exited 3: boom") {
		t.Errorf("lines = %q", say.lines)
	}
}

func TestParsersReadQuarantineAndTeamID(t *testing.T) {
	if !macfix.ListsQuarantine("com.apple.provenance\ncom.apple.quarantine\n") {
		t.Error("quarantine not found")
	}
	if macfix.ListsQuarantine("com.apple.provenance\n") {
		t.Error("quarantine invented")
	}
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"Identifier=x\nTeamIdentifier=Q6L2SF6YDW\n", "Q6L2SF6YDW", true},
		{"TeamIdentifier=not set", "not set", true},
		{"Identifier=x\r\nTeamIdentifier=Q6L2SF6YDW\r\nFormat=y\r\n", "Q6L2SF6YDW", true},
		{"nothing here", "", false},
	} {
		got, ok := macfix.ParseTeamID(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("ParseTeamID(%q) = %q, %v", c.in, got, ok)
		}
	}
}

func TestSudoInvocationKeepsPasswordOutOfArguments(t *testing.T) {
	args, input := macfix.SudoInvocation(nil, []string{"true"})
	if !reflect.DeepEqual(args, []string{"-n", "true"}) || input != nil {
		t.Errorf("no password: %q %v", args, input)
	}
	pw := "s3cret"
	args, input = macfix.SudoInvocation(&pw, []string{"true"})
	if !reflect.DeepEqual(args, []string{"-S", "-p", "", "true"}) || input == nil || *input != "s3cret\n" {
		t.Errorf("password: %q %v", args, input)
	}
}

func TestRemoteCommandLocatesLauncherWithoutMachineSpecificPath(t *testing.T) {
	cmd := macfix.RemoteCommand(macfix.ModeFix, "", nil, true)
	if !strings.HasPrefix(cmd, macfix.Launcher) || !strings.HasSuffix(cmd, " fix-claude-code fix --password-stdin") {
		t.Errorf("cmd = %q", cmd)
	}
	for _, want := range []string{"${AGENT_CONFIG_BIN_DIR:-$HOME/.local/bin}/agent-config", "/opt/homebrew/bin"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("cmd lacks %q", want)
		}
	}
	for _, bad := range []string{"/Users/", "/home/"} {
		if strings.Contains(cmd, bad) {
			t.Errorf("cmd contains %q", bad)
		}
	}
}

func TestDiagnoseNeverAsksTheRemoteForAPassword(t *testing.T) {
	if cmd := macfix.RemoteCommand(macfix.ModeDiagnose, "", nil, false); strings.Contains(cmd, "--password") {
		t.Errorf("cmd = %q", cmd)
	}
}

func TestBinaryAndTimeoutAreForwardedWithBinaryQuoted(t *testing.T) {
	sec := 30.0
	cmd := macfix.RemoteCommand(macfix.ModeDiagnose, "it's here/claude", &sec, false)
	if !strings.Contains(cmd, `--binary 'it'\''s here/claude'`) || !strings.Contains(cmd, "--timeout 30") {
		t.Errorf("cmd = %q", cmd)
	}
}

func TestShellQuoteSurvivesQuoteInjection(t *testing.T) {
	if got, want := macfix.ShellQuote("a'; rm -rf ~; echo '"), `'a'\''; rm -rf ~; echo '\'''`; got != want {
		t.Errorf("ShellQuote = %s", got)
	}
}

func TestHostsThatSSHWouldReadAsOptionsAreRejected(t *testing.T) {
	for host, want := range map[string]bool{
		"personal": true, "dev@personal.local": true, "-oProxyCommand=evil": false, "host name": false, "": false,
	} {
		if got := macfix.IsSafeHost(host); got != want {
			t.Errorf("IsSafeHost(%q) = %v", host, got)
		}
	}
}

func TestSSHArgsAreNonInteractiveAndEndOptionParsingBeforeHost(t *testing.T) {
	args := macfix.SSHArgs("personal", "cmd")
	found := false
	for _, a := range args {
		found = found || a == "BatchMode=yes"
	}
	if !found {
		t.Errorf("args = %q", args)
	}
	if tail := args[len(args)-3:]; !reflect.DeepEqual(tail, []string{"--", "personal", "cmd"}) {
		t.Errorf("tail = %q", tail)
	}
}

func TestSSHHostsFromListsConcreteAliasesOnce(t *testing.T) {
	config := strings.Join([]string{
		"Host *", "  ServerAliveInterval 30", "host personal laptop.local", "Host=work",
		"Host *.corp !bad dev?", "Host personal", "Host -oProxyCommand=evil", "Match host x",
	}, "\n")
	if got, want := macfix.SSHHostsFrom(config), []string{"personal", "laptop.local", "work"}; !reflect.DeepEqual(got, want) {
		t.Errorf("hosts = %q", got)
	}
	if got := macfix.SSHHostsFrom(""); got == nil || len(got) != 0 {
		t.Errorf("empty config = %#v", got)
	}
}

func TestRemoteVersionProblemNamesAnOldRemoteBeforeAnythingRuns(t *testing.T) {
	zero, c127, c255 := 0, 127, 255
	for _, v := range []string{"0.23.0\n", "0.30.1\n", "1.0.0", "0.26.0\n", "0.30.0-dev", "1.2.3+build.5"} {
		if p := macfix.RemoteVersionProblem("mac", &zero, v); p != "" {
			t.Errorf("%q: %s", v, p)
		}
	}
	for _, c := range []struct {
		status *int
		out    string
		want   []string
	}{
		{&zero, "0.22.0\n", []string{"older than 0.23.0", "self-update"}},
		{&zero, "0.23.0-rc.1", []string{"older than 0.23.0"}},
		{&c127, "", []string{"install it there first"}},
		{&zero, "not a version", []string{"install it there first"}},
		{nil, "0.30.0", []string{"install it there first"}},
		{&c255, "", []string{"could not reach mac"}},
	} {
		p := macfix.RemoteVersionProblem("mac", c.status, c.out)
		for _, w := range c.want {
			if !strings.Contains(p, w) {
				t.Errorf("%q: problem %q lacks %q", c.out, p, w)
			}
		}
	}
}

func TestVersionAtLeastComparesEachPartAsANumber(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"0.9.0", "0.23.0", false}, {"0.23.0", "0.23.0", true}, {"0.100.0", "0.23.0", true},
		{"0.23.0-rc.1", "0.23.0", false}, {"0.23.0", "0.23.0-rc.1", true}, {"0.23.0+b1", "0.23.0", true},
	} {
		if got := macfix.VersionAtLeast(c.a, c.b); got != c.want {
			t.Errorf("VersionAtLeast(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

func TestVersionAtLeastOrdersPreReleasesBySemver(t *testing.T) {
	order := []string{
		"1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2",
		"1.0.0-beta.11", "1.0.0-rc.1", "1.0.0",
	}
	for i, lo := range order {
		for j, hi := range order {
			if got, want := macfix.VersionAtLeast(hi, lo), j >= i; got != want {
				t.Errorf("VersionAtLeast(%s, %s) = %v, want %v", hi, lo, got, want)
			}
		}
	}
}

func TestFormatNumberMatchesJavaScript(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{20, "20"}, {1.5, "1.5"}, {0.001, "0.001"}, {1e21, "1e+21"}, {1e-7, "1e-7"},
		{math.Inf(1), "Infinity"}, {math.Inf(-1), "-Infinity"}, {math.NaN(), "NaN"}, {0, "0"},
		{1e20, "100000000000000000000"}, {1.5e-7, "1.5e-7"},
	} {
		if got := macfix.FormatNumber(c.in); got != c.want {
			t.Errorf("FormatNumber(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}
