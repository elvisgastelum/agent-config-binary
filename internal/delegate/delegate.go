// Package delegate runs one ladder agent headlessly through a runtime's own CLI and returns
// only the agent's reply (src/delegate.ts). It climbs the ladder by itself (fast, balanced,
// deep on partial, escalate or failure) within an overall time budget. The refusal to run
// inside an agent it started relies on an inherited environment marker plus the agents'
// instructions: it stops honest recursion, but an edit agent with a shell could unset the
// marker, so it is not a sandbox.
package delegate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/elvisgastelum/agent-config/internal/content"
	"github.com/elvisgastelum/agent-config/internal/paths"
	"github.com/elvisgastelum/agent-config/internal/runtimes"
	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// DelegatedEnv is set in every process delegate starts; its presence means "already delegated".
const DelegatedEnv = "AGENT_CONFIG_DELEGATED"

// LegacyDelegatedEnv is the same marker under the pre-rename name, still honoured.
const LegacyDelegatedEnv = "MODEL_LADDER_DELEGATED"

// jsSpace is what JavaScript's String.prototype.trim and the regexp \s class match.
const jsSpace = " \t\n\v\f\r\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// maxBuffer caps a child's stdout, like spawnSync's maxBuffer.
const maxBuffer = 64 * 1024 * 1024

// Status is how an attempt ended.
type Status string

// Attempt statuses.
const (
	StatusDone     Status = "done"
	StatusPartial  Status = "partial"
	StatusEscalate Status = "escalate"
	StatusError    Status = "error"
)

// Attempt is one rung's result.
type Attempt struct {
	Tier       tiers.Tier
	Model      string
	Status     Status
	DurationMs int64
	Reply      string
	// Error is "" when the attempt did not fail.
	Error string
}

// Request is what to delegate.
type Request struct {
	Role    tiers.Role
	Tier    tiers.Tier
	Runtime tiers.Runtime
	Prompt  string
	Cwd     string
	Climb   bool
	// Timeout limits one rung.
	Timeout time.Duration
	// MaxTime limits all rungs together.
	MaxTime time.Duration
	// Verify is edit only: the one shell command the agent may run to check its change.
	Verify string
}

// Invocation is the command that runs one rung.
type Invocation struct {
	Bin  string
	Args []string
	// Stdin is the input piped to the command, "" for none.
	Stdin string
	// OutFile is where Codex writes its final message instead of stdout.
	OutFile string
}

// SafePrompt gives a task that starts with "-" a leading word: runtimes that take the prompt
// as a bare positional argument would parse it as an option.
func SafePrompt(prompt string) string {
	if strings.HasPrefix(strings.TrimLeft(prompt, jsSpace), "-") {
		return "Task:\n" + prompt
	}
	return prompt
}

func withVerify(prompt, verify string) string {
	if verify != "" {
		return prompt + "\n\nVerify command (the only shell command you may run): " + verify
	}
	return prompt
}

// BuildInvocation is the command that runs the request on one tier (invocation).
func BuildInvocation(req Request, tier tiers.Tier, tm tiers.TierMap, prompt, scratch string) Invocation {
	model, effort := tm[tier].Model, tm[tier].Effort
	name := tiers.AgentName(req.Role, tier)
	verify := ""
	if req.Role == tiers.RoleEdit {
		verify = req.Verify
	}
	task := SafePrompt(withVerify(prompt, verify))
	switch req.Runtime {
	case tiers.Claude:
		// Edit agents may run only the verify command and reviewers only read-only git, never an
		// arbitrary shell.
		var shell []string
		switch req.Role {
		case tiers.RoleEdit:
			if req.Verify != "" {
				shell = []string{"Bash(" + req.Verify + ")"}
			}
		case tiers.RoleReview:
			for _, c := range runtimes.ReviewGitCommands {
				shell = append(shell, "Bash("+c+":*)")
			}
		}
		var mcp []string
		if _, ok := runtimes.ClaudeMCPRoles[req.Role]; ok {
			mcp = runtimes.ClaudeFigmaServers
		}
		var tools []string
		for _, t := range runtimes.ClaudeTools[req.Role] {
			if t != "Bash" {
				tools = append(tools, t)
			}
		}
		tools = append(append(tools, shell...), mcp...)
		args := append([]string{"-p", "--agent", name, "--output-format", "json", "--allowedTools"}, tools...)
		if req.Role == tiers.RoleEdit {
			args = append(args, "--permission-mode", "acceptEdits")
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		return Invocation{Bin: "claude", Args: append(args, "--", task)}
	case tiers.OpenCode:
		// Tool limits come from the installed agent file, checked by AgentFileProblem.
		args := []string{"run", "--agent", name}
		if model != "" {
			args = append(args, "--model", model)
		}
		return Invocation{Bin: "opencode", Args: append(args, task)}
	case tiers.Codex:
		outFile := filepath.Join(scratch, "last-message.txt")
		sandbox := "workspace-write"
		if runtimes.ReadOnlyRole(req.Role) {
			sandbox = "read-only"
		}
		var args []string
		if req.Role == tiers.RoleResearch {
			// Live web search is a global flag, so it goes before the subcommand.
			args = append(args, "--search")
		}
		args = append(args, "exec", "--skip-git-repo-check", "--ephemeral", "-C", req.Cwd, "-s", sandbox,
			"-c", `model_reasoning_effort="`+string(effort)+`"`, "-o", outFile)
		if model != "" {
			args = append(args, "-m", model)
		}
		// Codex has no flag to pick a custom agent, so the agent's instructions lead the prompt.
		return Invocation{
			Bin:     "codex",
			Args:    append(args, "-"),
			Stdin:   content.AgentBody(req.Role, tier) + "\n\n" + task,
			OutFile: outFile,
		}
	case tiers.Pi:
		// Pi cannot limit bash to one command, so edits get bash only when a verify command is set.
		var tools []string
		for _, t := range runtimes.PiTools[req.Role] {
			if t != "bash" || req.Role != tiers.RoleEdit || req.Verify != "" {
				tools = append(tools, t)
			}
		}
		args := []string{"-p", "--no-session", "--tools", strings.Join(tools, ","), "--thinking", string(effort)}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, "--append-system-prompt", content.AgentBody(req.Role, tier))
		return Invocation{Bin: "pi", Args: append(args, task)}
	}
	return Invocation{}
}

// AgentFileProblem explains why an installed agent definition cannot be trusted for tool
// limits, or returns "" when it is fine. Runtimes that select the agent by name depend on it.
func AgentFileProblem(p paths.Paths, runtime tiers.Runtime, role tiers.Role, tier tiers.Tier) string {
	name := tiers.AgentName(role, tier)
	var file string
	switch runtime {
	case tiers.Claude:
		file = filepath.Join(p.ClaudeDir(), "agents", name+".md")
	case tiers.OpenCode:
		file = filepath.Join(p.OpencodeDir(), "agents", name+".md")
	default:
		return ""
	}
	fix := "run `agent-config install model-ladder --runtime " + string(runtime) + "`"
	if _, err := os.Stat(file); err != nil {
		return name + " is not installed for " + string(runtime) + "; " + fix
	}
	if runtime == tiers.OpenCode && runtimes.ReadOnlyRole(role) {
		data, err := os.ReadFile(file)
		if err != nil {
			return err.Error()
		}
		text := string(data)
		editDenied := editDenyRe.MatchString(text)
		bashRe := bashDenyRe
		if role == tiers.RoleReview {
			bashRe = starDenyRe
		}
		if !editDenied || !bashRe.MatchString(text) {
			return name + " no longer denies edit and bash (changed since install); " + fix
		}
	}
	return ""
}

var (
	editDenyRe = regexp.MustCompile(`(?m)^[` + jsSpace + `]+edit:[` + jsSpace + `]*deny[` + jsSpace + `]*$`)
	bashDenyRe = regexp.MustCompile(`(?m)^[` + jsSpace + `]+bash:[` + jsSpace + `]*deny[` + jsSpace + `]*$`)
	starDenyRe = regexp.MustCompile(`(?m)^[` + jsSpace + `]+"\*":[` + jsSpace + `]*deny[` + jsSpace + `]*$`)
	statusRe   = regexp.MustCompile(`(?im)^[` + jsSpace + `]*STATUS:[` + jsSpace + `]*(done|partial|escalate)\b`)
	noRetryRe  = regexp.MustCompile(`not on PATH|not installed for|changed since install`)
)

// ParseStatus reads the STATUS line of a reply, "partial" when there is none.
func ParseStatus(reply string) Status {
	if m := statusRe.FindStringSubmatch(reply); m != nil {
		return Status(strings.ToLower(m[1]))
	}
	return StatusPartial
}

func jsTrim(s string) string { return strings.Trim(s, jsSpace) }

// jsTruthy is JavaScript truthiness for a decoded JSON value.
func jsTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		return x != ""
	}
	return true
}

// extractReply unwraps the reply: Claude's --output-format json wraps it; the others print it
// as is.
func extractReply(runtime tiers.Runtime, stdout string) (reply, errMsg string) {
	if runtime != tiers.Claude {
		return jsTrim(stdout), ""
	}
	var data any
	if err := json.Unmarshal([]byte(stdout), &data); err != nil || data == nil {
		return jsTrim(stdout), ""
	}
	obj, ok := data.(map[string]any)
	if !ok {
		return "", ""
	}
	result := obj["result"]
	if jsTruthy(obj["is_error"]) {
		if s, ok := result.(string); ok {
			reply = s
		}
		switch sub := obj["subtype"].(type) {
		case nil:
			errMsg = "agent error"
		case string:
			errMsg = sub
		default:
			b, _ := json.Marshal(sub)
			errMsg = string(b)
		}
		return reply, errMsg
	}
	switch r := result.(type) {
	case string:
		return jsTrim(r), ""
	case nil:
		return "", ""
	}
	return jsTrim(stdout), ""
}

var errnoNames = map[syscall.Errno]string{
	syscall.EACCES: "EACCES", syscall.EPERM: "EPERM", syscall.ENOEXEC: "ENOEXEC",
	syscall.ENOTDIR: "ENOTDIR", syscall.E2BIG: "E2BIG", syscall.ENOMEM: "ENOMEM",
	syscall.EAGAIN: "EAGAIN", syscall.EMFILE: "EMFILE", syscall.ELOOP: "ELOOP",
	syscall.ENAMETOOLONG: "ENAMETOOLONG", syscall.EISDIR: "EISDIR", syscall.ENFILE: "ENFILE",
}

var signalNames = map[syscall.Signal]string{
	syscall.SIGHUP: "SIGHUP", syscall.SIGINT: "SIGINT", syscall.SIGQUIT: "SIGQUIT",
	syscall.SIGILL: "SIGILL", syscall.SIGTRAP: "SIGTRAP", syscall.SIGABRT: "SIGABRT",
	syscall.SIGBUS: "SIGBUS", syscall.SIGFPE: "SIGFPE", syscall.SIGKILL: "SIGKILL",
	syscall.SIGSEGV: "SIGSEGV", syscall.SIGPIPE: "SIGPIPE", syscall.SIGALRM: "SIGALRM",
	syscall.SIGTERM: "SIGTERM",
}

func signalName(s syscall.Signal) string {
	if n, ok := signalNames[s]; ok {
		return n
	}
	return s.String()
}

// startFailure is the message for a command that could not start.
func startFailure(bin string, err error) string {
	if errors.Is(err, fs.ErrNotExist) {
		return bin + " is not installed or not on PATH"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if n, ok := errnoNames[errno]; ok {
			return "spawnSync " + bin + " " + n
		}
	}
	return err.Error()
}

// limitWriter keeps up to max bytes and cancels the command when more arrive.
type limitWriter struct {
	buf      bytes.Buffer
	max      int
	cancel   context.CancelFunc
	overflow bool
}

func (w *limitWriter) Write(b []byte) (int, error) {
	if w.buf.Len()+len(b) > w.max {
		w.overflow = true
		w.cancel()
		return len(b), nil
	}
	return w.buf.Write(b)
}

// lookPath finds bin on the PATH of the child's environment, like Node's spawn does. On
// Windows, as libuv's search_path, it tries the name as given only when it has an extension,
// then with .com and .exe, and needs no exec bit (Windows reports none). Unlike libuv it does
// not look in the child's working directory first: a runtime is only ever found on PATH.
func lookPath(p paths.Paths, bin string) (string, bool) {
	if strings.ContainsRune(bin, filepath.Separator) {
		return bin, true
	}
	names := []string{bin}
	if runtime.GOOS == "windows" {
		names = []string{bin + ".com", bin + ".exe"}
		if filepath.Ext(bin) != "" {
			names = append([]string{bin}, names...)
		}
	}
	for _, dir := range filepath.SplitList(p.Var("PATH")) {
		if dir == "" {
			dir = "."
		}
		for _, name := range names {
			full := filepath.Join(dir, name)
			if st, err := os.Stat(full); err == nil && !st.IsDir() && (runtime.GOOS == "windows" || st.Mode()&0o111 != 0) {
				return full, true
			}
		}
	}
	return "", false
}

// childEnv is the captured environment with the delegation marker set.
func childEnv(p paths.Paths) []string {
	env := []string{}
	for _, kv := range p.Environ() {
		if !strings.HasPrefix(kv, DelegatedEnv+"=") {
			env = append(env, kv)
		}
	}
	return append(env, DelegatedEnv+"=1")
}

// Runner runs requests with an environment and agent directories from Paths.
type Runner struct {
	// Paths gives the child's environment and the agent directories.
	Paths paths.Paths
	// OnStart is called before each rung starts, for progress output; it may be nil.
	OnStart func(tier tiers.Tier, model string)
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

func jsRoundSeconds(d time.Duration) int64 {
	return int64(math.Floor(float64(d.Milliseconds())/1000 + 0.5))
}

func (r Runner) failure(ctx context.Context, bin string, err error, stderr string, timeout time.Duration) string {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timed out after " + strconv.FormatInt(jsRoundSeconds(timeout), 10) + "s"
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return bin + " was killed by " + signalName(ws.Signal())
		}
		lines := strings.Split(jsTrim(stderr), "\n")
		if len(lines) > 3 {
			lines = lines[len(lines)-3:]
		}
		tail := strings.Join(lines, " ")
		msg := fmt.Sprintf("%s exited with %d", bin, ee.ExitCode())
		if tail != "" {
			msg += ": " + tail
		}
		return msg
	}
	return startFailure(bin, err)
}

func (r Runner) runOnce(req Request, tier tiers.Tier, tm tiers.TierMap, prompt string, timeout time.Duration) Attempt {
	started := time.Now()
	model := tm[tier].Model
	if model == "" {
		model = "session model"
	}
	if problem := AgentFileProblem(r.Paths, req.Runtime, req.Role, tier); problem != "" {
		return Attempt{Tier: tier, Model: model, Status: StatusError, Error: problem}
	}
	scratch, err := os.MkdirTemp("", "agent-config-delegate-")
	if err != nil {
		return Attempt{Tier: tier, Model: model, Status: StatusError, Error: err.Error()}
	}
	defer os.RemoveAll(scratch)
	inv := BuildInvocation(req, tier, tm, prompt, scratch)
	fail := func(msg string) Attempt {
		return Attempt{Tier: tier, Model: model, Status: StatusError, DurationMs: time.Since(started).Milliseconds(), Error: msg}
	}
	bin, found := lookPath(r.Paths, inv.Bin)
	if !found {
		return fail(inv.Bin + " is not installed or not on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	stdout := &limitWriter{max: maxBuffer, cancel: cancel}
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, inv.Args...)
	cmd.Dir = req.Cwd
	cmd.Stdin = strings.NewReader(inv.Stdin)
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	cmd.Env = childEnv(r.Paths)
	// Node's spawnSync ends a timed-out child with SIGTERM; WaitDelay still falls back to Kill.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 3 * time.Second
	err = cmd.Start()
	if err == nil {
		err = cmd.Wait()
		if errors.Is(err, exec.ErrWaitDelay) {
			err = nil
		}
	}
	if stdout.overflow {
		return fail("spawnSync " + inv.Bin + " ENOBUFS")
	}
	if err != nil {
		return fail(r.failure(ctx, inv.Bin, err, stderr.String(), timeout))
	}
	out := stdout.buf.String()
	if inv.OutFile != "" {
		// Fall back to stdout when Codex did not write the file.
		if data, err := os.ReadFile(inv.OutFile); err == nil {
			out = string(data)
		}
	}
	durationMs := time.Since(started).Milliseconds()
	reply, errMsg := extractReply(req.Runtime, out)
	if errMsg != "" {
		return Attempt{Tier: tier, Model: model, Status: StatusError, DurationMs: durationMs, Reply: reply, Error: errMsg}
	}
	return Attempt{Tier: tier, Model: model, Status: ParseStatus(reply), DurationMs: durationMs, Reply: reply}
}

// utf16Prefix is the first n UTF-16 code units of s, like JavaScript's slice(0, n). A cut
// through a surrogate pair drops the lone half instead of keeping it.
func utf16Prefix(s string, n int) string {
	units := utf16.Encode([]rune(s))
	if len(units) <= n {
		return s
	}
	units = units[:n]
	if n > 0 && units[n-1] >= 0xD800 && units[n-1] < 0xDC00 {
		units = units[:n-1]
	}
	return string(utf16.Decode(units))
}

// workingTreeChanges is what an edit rung left in the working tree, so the next rung
// continues from it; "" when git fails.
func (r Runner) workingTreeChanges(cwd string) string {
	git, found := lookPath(r.Paths, "git")
	if !found {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, "-C", cwd, "diff", "--stat")
	cmd.Env = r.Paths.Environ()
	cmd.WaitDelay = 3 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return ""
	}
	return utf16Prefix(jsTrim(out.String()), 1500)
}

func (r Runner) escalationPrompt(req Request, previous Attempt) string {
	summary := previous.Error
	if summary == "" {
		summary = utf16Prefix(previous.Reply, 2000)
	}
	text := req.Prompt + "\n\nPrevious attempt (" + string(previous.Tier) + " rung, STATUS: " + string(previous.Status) + "):\n" + summary
	if req.Role == tiers.RoleEdit {
		if changes := r.workingTreeChanges(req.Cwd); changes != "" {
			text += "\n\nThe previous attempt already changed these files; inspect them (git diff) and continue from their current state instead of starting over:\n" + changes
		} else {
			text += "\n\nThe previous attempt may have changed files; check the working tree before editing."
		}
	}
	return text
}

// Run runs the request, climbing one rung at a time while replies are not done.
func (r Runner) Run(req Request, tm tiers.TierMap) []Attempt {
	now := r.Now
	if now == nil {
		now = time.Now
	}
	deadline := now().Add(req.MaxTime)
	var attempts []Attempt
	prompt := req.Prompt
	start := 0
	for i, t := range tiers.Tiers {
		if t == req.Tier {
			start = i
		}
	}
	for _, tier := range tiers.Tiers[start:] {
		remaining := deadline.Sub(now())
		if remaining <= 0 {
			break
		}
		model := tm[tier].Model
		if model == "" {
			model = "session model"
		}
		if r.OnStart != nil {
			r.OnStart(tier, model)
		}
		attempt := r.runOnce(req, tier, tm, prompt, min(req.Timeout, remaining))
		attempts = append(attempts, attempt)
		if attempt.Status == StatusDone || !req.Climb {
			break
		}
		// A missing runtime or agent will not get better on a higher rung.
		if attempt.Error != "" && noRetryRe.MatchString(attempt.Error) {
			break
		}
		prompt = r.escalationPrompt(req, attempt)
	}
	return attempts
}
