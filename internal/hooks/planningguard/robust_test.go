package planningguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

const planningLine = `{"type":"user","message":{"content":"<command-name>/planning</command-name>"}}`

// testHost runs in dir with only PATH set; Getwd fails when wdErr is set.
func testHost(dir string, wdErr error) Host {
	return Host{
		Env:     func(string) string { return "" },
		Environ: func() []string { return []string{"PATH=" + paths.FromOS().Var("PATH")} },
		Getwd: func() (string, error) {
			if wdErr != nil {
				return "", wdErr
			}
			return dir, nil
		},
	}
}

// gitRepo makes a repository with a .plans folder and returns its real path.
func gitRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-c", "init.templateDir=", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(root, ".plans", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return root
}

func writeTranscript(t *testing.T, dir, text string) string {
	t.Helper()
	path := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPlanningActiveLines(t *testing.T) {
	for text, want := range map[string]bool{
		"":                           false,
		planningLine:                 true,
		planningLine + "\n":          true,
		"garbage\n" + planningLine:   true,
		planningLine + "\r\n{":       true,
		"{\n\"planning\"\n[planning": false,
		"\ufeff" + planningLine:      false, // JSON.parse rejects a BOM
		planningLine + " x":          false,
		`{"type":"user","n":1e999,"message":{"content":"<command-name>/planning</command-name>"}}`:                     true,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"planning"}}]}}`: true,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"Planning"}}]}}`: false,
		`{"type":"assistant","message":{"content":"planning"}}`:                                                        false,
		`{"type":"user","message":{"content":["<command-name>/planning</command-name>"]}}`:                             false,
		`["planning"]`:                          false,
		`"planning"`:                            false,
		strings.Repeat("[", 20000) + "planning": false,
	} {
		if got := PlanningActive(strings.NewReader(text)); got != want {
			t.Errorf("PlanningActive(%.80q) = %v, want %v", text, got, want)
		}
	}
}

// repeatReader yields n bytes of b, without holding them.
type repeatReader struct {
	b byte
	n int
}

func (r *repeatReader) Read(p []byte) (int, error) {
	if r.n == 0 {
		return 0, io.EOF
	}
	k := min(len(p), r.n)
	for i := range k {
		p[i] = r.b
	}
	r.n -= k
	return k, nil
}

// TestPlanningActiveBounded: a line longer than MaxTranscriptLine is skipped without being
// held, and the scan goes on with the next line.
func TestPlanningActiveBounded(t *testing.T) {
	long := func(tail string) io.Reader {
		return io.MultiReader(strings.NewReader(`{"planning":"`), &repeatReader{'a', MaxTranscriptLine}, strings.NewReader(tail))
	}
	if PlanningActive(long(`"}`)) {
		t.Error("an over-long line counted")
	}
	if !PlanningActive(long("\"}\n" + planningLine + "\n")) {
		t.Error("the line after an over-long one was not read")
	}
}

func TestTranscriptPaths(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(writeTranscript(t, dir, planningLine), link); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for path, want := range map[any]bool{
			nil: false, 1.5: false, "": false, dir: false, fifo: false,
			filepath.Join(dir, "missing"): false, link: true,
		} {
			if got := transcriptActive(path); got != want {
				t.Errorf("transcriptActive(%v) = %v, want %v", path, got, want)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("transcript read blocked")
	}
}

// TestRunMalformedInput: input that is not one JSON value, or not an object, lets the call
// through with no output.
func TestRunMalformedInput(t *testing.T) {
	root := gitRepo(t)
	transcript := writeTranscript(t, t.TempDir(), planningLine)
	for _, stdin := range []string{
		"", " ", "{", "null", "[]", "1", `"x"`, "{}", "{} {}", `{"a":1}x`, "\x00", "\xff\xfe",
		`{"tool_name":"Edit"}{}`,
		`[{"tool_name":"Edit","tool_input":{"file_path":"x"},"transcript_path":"` + transcript + `"}]`,
		`{"tool_name":"Edit","tool_input":{"file_path":"x"},"transcript_path":["` + transcript + `"]}`,
	} {
		var out bytes.Buffer
		if code := Run(strings.NewReader(stdin), &out, testHost(root, nil)); code != 0 || out.Len() != 0 {
			t.Errorf("Run(%q) = %d, %q", stdin, code, out.String())
		}
	}
}

// TestRulesFailClosed: inside a rule, a malformed call or an error denies.
func TestRulesFailClosed(t *testing.T) {
	root := gitRepo(t)
	g := New(testHost(root, errors.New("cwd gone")))
	for _, c := range []struct {
		rule  Rule
		input any
		want  string
	}{
		{FileWriteRule, map[string]any{"tool_name": "Write", "tool_input": map[string]any{"file_path": ".plans/x/a.md"}}, FileWriteDetail},
		{FileWriteRule, map[string]any{"tool_name": "Write", "cwd": root, "tool_input": map[string]any{"file_path": ".plans/x/a.md"}}, ""},
		{FileWriteRule, map[string]any{"tool_name": "Write", "cwd": root, "tool_input": "x"}, FileWriteDetail},
		{FileWriteRule, map[string]any{"tool_name": "NotebookEdit", "cwd": root, "tool_input": map[string]any{"file_path": ".plans/x/a.ipynb"}}, FileWriteDetail},
		{FileWriteRule, map[string]any{"tool_name": "Write", "cwd": root, "tool_input": map[string]any{"file_path": "~/.plans/a"}}, FileWriteDetail},
		{FileWriteRule, map[string]any{"tool_name": "Write", "cwd": root, "tool_input": map[string]any{"file_path": ".plans"}}, FileWriteDetail},
		{FileWriteRule, map[string]any{"tool_name": "Write", "cwd": root, "tool_input": map[string]any{"file_path": ".plans/../x"}}, FileWriteDetail},
		{ShellWriteRule, map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "ls"}}, ShellWriteDetail},
		{ShellWriteRule, map[string]any{"tool_name": "Bash", "cwd": root, "tool_input": map[string]any{"command": ""}}, ShellWriteDetail},
		{ShellWriteRule, map[string]any{"tool_name": "Bash", "cwd": root, "tool_input": map[string]any{"command": "ls > .plans/x/out"}}, ""},
		// popd leaves the folder unknown; then a relative path needs process.cwd(), which fails.
		{ShellWriteRule, map[string]any{"tool_name": "Bash", "cwd": root, "tool_input": map[string]any{"command": "popd; touch /tmp/x"}}, ShellWriteDetail},
		{WriterAgentRule, map[string]any{"tool_name": "Task", "tool_input": map[string]any{"subagent_type": " \u3000"}}, WriterAgentDetail(MissingAgentType)},
		{WriterAgentRule, map[string]any{"tool_name": "Agent", "tool_input": map[string]any{"subagent_type": "x:LADDER-EDIT-deep"}}, WriterAgentDetail("x:LADDER-EDIT-deep")},
		// JavaScript lowers İ to "i̇", so this is not a ladder-edit agent.
		{WriterAgentRule, map[string]any{"tool_name": "Agent", "tool_input": map[string]any{"subagent_type": "ladder-edİt-fast"}}, ""},
		{T3LaunchRule, map[string]any{"tool_name": "mcp__t3-code__delegate_task"}, T3LaunchDetail("delegate_task")},
		{T3LaunchRule, map[string]any{"tool_name": "mcp__t3-code__t3_thread_read"}, ""},
	} {
		if got := c.rule(g, c.input); got != c.want {
			t.Errorf("%v: got %q, want %q", c.input, got, c.want)
		}
	}
}

// TestRepoRootIgnoresGitEnv: GIT_* variables cannot move the root, even when they are the
// whole environment or set on this process.
func TestRepoRootIgnoresGitEnv(t *testing.T) {
	root := gitRepo(t)
	other := gitRepo(t)
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	for _, environ := range [][]string{
		{"GIT_DIR=" + filepath.Join(other, ".git"), "GIT_WORK_TREE=" + other},
		{"PATH=" + paths.FromOS().Var("PATH"), "GIT_DIR=" + filepath.Join(other, ".git")},
	} {
		h := testHost(root, nil)
		h.Environ = func() []string { return environ }
		if got := New(h).RepoRoot(filepath.Join(root, ".plans", "x", "new")); got != root {
			t.Errorf("RepoRoot with %q = %q, want %q", environ, got, root)
		}
	}
}

// TestHasSubshellKeepsTSQuirk pins the TypeScript's code point / UTF-16 index mix: after two
// characters outside the BMP, the quoted "(" reads the kind of an unquoted character.
func TestHasSubshellKeepsTSQuirk(t *testing.T) {
	for command, want := range map[string]bool{
		`"("`:        false,
		`(cd x)`:     true,
		`$(cd x)`:    false,
		`é "("`:      false,
		"😀😀 \"(\"":   true,
		"😀😀 \"(\" ;": true,
	} {
		if got := hasSubshell(command, quoteKinds(command)); got != want {
			t.Errorf("hasSubshell(%q) = %v, want %v", command, got, want)
		}
	}
}

// TestNestedSubstitutionsStayFast: nesting past maxDepth denies, and each level is checked
// once per depth, not once per enclosing level.
func TestNestedSubstitutionsStayFast(t *testing.T) {
	root := gitRepo(t)
	command := strings.Repeat("$(echo ", 400) + "x" + strings.Repeat(")", 400)
	start := time.Now()
	got := New(testHost(root, nil)).commandWrites(command, known(root), 0)
	if got != ShellWriteDetail {
		t.Errorf("got %q", got)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("took %v", d)
	}
}

var commandSeeds = []string{
	"", "ls", "echo hi > .plans/x/a", "rm -rf src", "cat <<'EOF'\n$(rm x)\nEOF\n", "cat <<EOF",
	"<<", "<<-", "<<<x", "`", "`\\", "$(", "$((", "<(", ">(", "${", "${A:-$B}", "$", "\\", "'", "\"",
	"(cd .plans && rm x)", "cd .plans; rm x", "case x in a) rm y;; esac", "f() { rm x; }",
	"git -C . commit", "git branch --list x", "git tag -l", "git stash", "sqlite3 file:x",
	"python3 -msqlite3 .plans/x/db", "xargs -I{} rm {}", "find . -exec rm {} ;", "timeout",
	"timeout 5", "sudo -u", "env -u", "chmod", "chmod -x", "sh -c", "bash -c 'rm x'", "eval",
	"eval rm x", "wget -O", "curl -o", "dd of=x", "sed -i", "for f in a; do rm $f; done",
	"echo 😀😀 \"(\" && cd .plans && rm x", "\x00var", "a\x00b", "\xff", "\u2028", "cd ~; rm x",
	"cd -", "pushd", "popd", "{", "}", "!", "x=1 y=2", "> /dev/null", "2>&1 >&2 &>x", "|& ||",
}

// FuzzCommandWrites: no command line makes the shell check panic (the rule would fail closed,
// but a panic there is still a bug).
func FuzzCommandWrites(f *testing.F) {
	for _, s := range commandSeeds {
		f.Add(s)
	}
	root, err := filepath.EvalSymlinks(f.TempDir())
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, command string) {
		g := New(testHost(root, nil))
		g.commandWrites(command, known(root), 0)
		g.commandWrites(command, where{}, 0)
	})
}

// FuzzPlanningActive: no transcript content makes the scan panic.
func FuzzPlanningActive(f *testing.F) {
	for _, s := range []string{"", planningLine, "{\"type\":\"user\"", "\n\n", "planning\x00", "{\"planning\":1e999}",
		`{"type":"assistant","message":{"content":[null,1,"x",{"type":"tool_use","name":"Skill","input":null}]}}`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		PlanningActive(bytes.NewReader(data))
	})
}

// FuzzRun: no hook input makes the hook fail or print anything but nothing or a deny.
func FuzzRun(f *testing.F) {
	for _, s := range []string{"", "{}", `{"tool_name":"Bash","tool_input":{"command":"rm x"}}`} {
		f.Add(s)
	}
	dir := f.TempDir()
	transcript := filepath.Join(dir, "transcript.jsonl")
	if err := os.WriteFile(transcript, []byte(planningLine), 0o644); err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, stdin string) {
		for _, in := range []string{stdin, strings.Replace(stdin, "{", `{"transcript_path":"`+transcript+`",`, 1)} {
			var out bytes.Buffer
			if code := Run(strings.NewReader(in), &out, testHost(dir, nil)); code != 0 {
				t.Fatalf("exit %d", code)
			}
			if out.Len() != 0 && !strings.HasPrefix(out.String(), `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny"`) {
				t.Fatalf("stdout %q", out.String())
			}
		}
	})
}

// TestDeepNesting: JSON.parse takes input nested past encoding/json's 10000-level limit, so the
// guard must too, on stdin and in a transcript line, or it would let the call through.
func TestDeepNesting(t *testing.T) {
	root := gitRepo(t)
	deep := strings.Repeat("[", 20000) + strings.Repeat("]", 20000)
	transcript := writeTranscript(t, t.TempDir(), `{"type":"user","x":`+deep+`,"message":{"content":"<command-name>/planning</command-name>"}}`)
	if !PlanningActive(strings.NewReader(`{"type":"user","x":` + deep + `,"message":{"content":"<command-name>/planning</command-name>"}}`)) {
		t.Error("deeply nested /planning line not read")
	}
	stdin := `{"tool_name":"Write","cwd":"` + root + `","transcript_path":"` + transcript + `","tool_input":{"file_path":"/etc/x","x":` + deep + `}}`
	var out bytes.Buffer
	Run(strings.NewReader(stdin), &out, testHost(root, nil))
	if !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Errorf("deeply nested Write passed: %q", out.String())
	}
}

// TestInheritedEnvNames: the TypeScript splitter reads process.env[name], which finds the
// Object.prototype names. Here the two passes read the heredoc delimiter differently, so the
// splitter expands ${toString} instead of masking it, and the path stays outside .plans/.
func TestInheritedEnvNames(t *testing.T) {
	root := gitRepo(t)
	input := map[string]any{"tool_name": "Bash", "cwd": root, "tool_input": map[string]any{
		"command": "cat <<\\E\\F\nEF\nrm q/.${toString}./.plans/y\nE\\F"}}
	if got := ShellWriteRule(New(testHost(root, nil)), input); got != ShellWriteDetail {
		t.Errorf("got %q", got)
	}
}

// FuzzParseJSON: parseJSON agrees with encoding/json (UseNumber) on everything encoding/json
// can decode, and accepts nothing it rejects for any reason but nesting depth.
func FuzzParseJSON(f *testing.F) {
	for _, s := range []string{"", "{}", "[]", `{"a":[1,-2.5e+3,true,false,null,"é😀\ud800x"]}`,
		`{"a":1,"a":2}`, "01", "1.", "-", `"\x01"`, `"\uZZZZ"`, "[1,]", `{"a":1,}`, " \t\r\n1 ", "\xff", `"\xff"`,
		`[[[]]]`, `{"":{"":[{}]}}`, "nul", "1e", "-0", `"\/"`} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		got, ok := parseJSON(data)
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var want any
		err := dec.Decode(&want)
		wantOK := err == nil && dec.InputOffset() == int64(len(bytes.TrimRight(data, " \t\r\n")))
		if ok != wantOK {
			t.Fatalf("parseJSON(%q) ok = %v, encoding/json %v (%v)", data, ok, wantOK, err)
		}
		if ok && !reflect.DeepEqual(got, want) {
			t.Fatalf("parseJSON(%q) = %#v, encoding/json %#v", data, got, want)
		}
	})
}
