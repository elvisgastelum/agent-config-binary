// Package briefguard is the brief guard, a Claude Code PreToolUse hook (Agent, Task, Bash, Write
// and T3 Code's delegate_task, t3_thread_launch and create_threads) run as `agi hook
// brief-guard`. It is a port of assets/brief-guard.mjs from agent-config v0.26.0.
//
// It holds a /brief run to its structure:
//   - A delegated handoff whose prompt starts with `Phase: <phase>` runs on the rung that phase
//     allows: diagnose, plan and risk on deep; review on deep or balanced, and on fast only when
//     the line right under the phase line is `Fast review: approved by the user`. Edit and fix
//     handoffs are not checked. T3 Code's delegate_task is checked through its `task` and
//     `target.model`; t3_thread_launch and create_threads through their first prompt and model.
//   - A brief (`agent-config/briefs/<ID>.md`) must start with /continue and have every section
//     and phase the loop needs. A Write of a brief is checked before it lands. A Bash command
//     that copies to the clipboard and names a brief must be the copy alone (`pbcopy < <brief>`
//     or `cat <brief> | pbcopy`), since the guard runs before the command and anything beside
//     the copy could rewrite the brief; the brief on disk must exist and be complete.
//
// Any unexpected input or error lets the call through: the guard never breaks a session, so it
// always exits 0. Known deviations from the TS guard: an empty HOME lets a `~/` brief copy
// through (Node falls back to the user database), and a lone UTF-16 surrogate escape in the
// input decodes to U+FFFD, so a reason that echoes it prints U+FFFD where JSON.stringify
// prints the escape. Brief paths resolve `$VAR` from the hook's environment, so a variable set
// inside the same command is not seen and that copy goes through unchecked.
package briefguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/elvisgastelum/agent-config/internal/shellsplit"
)

// Name is the hook name: `agi hook brief-guard`.
const Name = "brief-guard"

// ---------------------------------------------------------------- handoffs

// The Claude tools that start a delegated agent; their prompt is the handoff.
var handoffTools = map[string]bool{"Agent": true, "Task": true}

// T3 Code's child-agent tool (its `task` is the handoff and `target.model` its model) and thread
// tools (the first prompt is the handoff: `message`, or each thread's `prompt`).
const (
	t3DelegateTool      = "mcp__t3-code__delegate_task"
	t3ThreadLaunchTool  = "mcp__t3-code__t3_thread_launch"
	t3CreateThreadsTool = "mcp__t3-code__create_threads"
)

// How a denial tells each T3 tool to set its model.
const (
	delegateModelFix = "In delegate_task, set `target.model`"
	launchModelFix   = "In t3_thread_launch, set `modelSelection.model`"
	createModelFix   = "In create_threads, set each thread's `target.model`"
)

// phaseRungs are the rungs each checked phase may run on; edit and fix are absent, so they are
// not checked.
var phaseRungs = map[string][]string{
	"diagnose": {"deep"},
	"plan":     {"deep"},
	"risk":     {"deep"},
	"review":   {"deep", "balanced"},
}

const (
	reviewPhase = "review"
	fastRung    = "fast"
	deepRung    = "deep"
)

// FastReviewApproval is the exact line, right under the phase line, that lets a review run on the
// fast rung.
const FastReviewApproval = "Fast review: approved by the user"

// ladderAgent matches ladder and planner agents, which carry their rung in their name:
// ladder-read-deep, ladder-edit-fast, ladder-reviewer-balanced, planner-balanced.
var ladderAgent = regexp.MustCompile(`^(?:ladder-(?:read|explorer|researcher|designer|user-experience|edit|reviewer)|planner)-(fast|balanced|deep)$`)

// orchestrator has no rung in its name: it always runs on the deep rung.
const orchestrator = "ladder-orchestrator"

const (
	readAgentPrefix   = "ladder-read-"
	reviewAgentPrefix = "ladder-reviewer-"
)

// modelFamilyRungs are model families and their rung; an alias (haiku) or a full ID
// (claude-haiku-5-5) names one.
var modelFamilyRungs = [][2]string{{"haiku", "fast"}, {"sonnet", "balanced"}, {"opus", "deep"}}

// ---------------------------------------------------------------- briefs

const (
	shellTool = "Bash"
	// writeTool is Claude's file-writing tool; a brief written with it is checked before it lands.
	writeTool = "Write"
)

// briefPath matches a brief in <state dir>/agent-config/briefs; the skill's own brief folder
// does not match.
var briefPathRE = regexp.MustCompile(`(^|/)agent-config/briefs/[^/]+\.md$`)

// continueCommand is what a brief opens with: `/continue` or `/continue parallel <n>`.
const continueCommand = "/continue"

// BriefSections are the headings every brief has.
var BriefSections = []string{
	"# Brief:",
	"## Epic",
	"## Queue",
	"## Loop per ticket",
	"## Model routing",
	"## Stop and report",
}

// BriefPhases are the phase lines every brief's loop names.
var BriefPhases = []string{"Phase: plan", "Phase: risk", "Phase: review"}

// clipboardTools put their input on the clipboard, matched on the command's name.
var clipboardTools = map[string]bool{
	"pbcopy": true, "wl-copy": true, "xclip": true, "xsel": true, "clip": true, "clip.exe": true,
	"Set-Clipboard": true,
}

// catCommand is the reader allowed in front of a clipboard tool: `cat <brief> | pbcopy`.
const catCommand = "cat"

// copyForms is how a brief may be copied: alone, so nothing in the same command writes it after
// the check.
const copyForms = "`pbcopy < <brief>` or `cat <brief> | pbcopy` (or another clipboard tool)"

// textCommands take text they print as arguments, not files they read: a brief path there is
// text.
var textCommands = map[string]bool{"echo": true, "printf": true}

// assignment and wrappers are shell-split.mjs ASSIGNMENT and WRAPPERS, which the TS guard
// imports; internal/shellsplit keeps its copies unexported.
var (
	assignment = regexp.MustCompile(`^\w+=`)
	wrappers   = map[string]bool{"command": true, "env": true, "exec": true, "nohup": true, "sudo": true, "time": true}
)

// variableName finds the names a command could expand (`$NAME`, `${NAME...}`), so the parse
// sees the same values it would read from process.env.
var variableName = regexp.MustCompile(`\$\{?(\w+)`)

// ---------------------------------------------------------------- hook protocol

// Env looks up an environment variable; "" means unset, as in the TS `||` reads.
type Env func(name string) string

// Run is the hook: it reads the hook JSON from stdin and writes the deny decision to stdout, or
// nothing to let the call through. It always returns exit code 0.
func Run(stdin io.Reader, stdout io.Writer, env Env) int {
	data, err := io.ReadAll(stdin)
	if err != nil {
		return 0
	}
	// UseNumber keeps numbers too large for a float64 (JSON.parse makes them Infinity) from
	// failing the decode.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var input any
	if dec.Decode(&input) != nil || dec.InputOffset() != int64(len(bytes.TrimRight(data, " \t\r\n"))) {
		return 0
	}
	reason, ok := Decide(input, env)
	if !ok {
		return 0
	}
	_, _ = io.WriteString(stdout, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":`+quote(reason)+`}}`)
	return 0
}

// Decide returns the reason to deny a decoded hook input, and false to let the call through
// (decide() in brief-guard.mjs). env stands in for process.env: shell variables and HOME.
func Decide(input any, env Env) (string, bool) {
	in, _ := input.(map[string]any)
	tool, _ := in["tool_name"].(string)
	args, _ := in["tool_input"].(map[string]any)
	if handoffTools[tool] {
		if prompt, ok := args["prompt"].(string); ok {
			return handoff(prompt, args["subagent_type"], args["model"], "")
		}
	}
	switch tool {
	case t3DelegateTool:
		if task, ok := args["task"].(string); ok {
			return handoff(task, nil, field(args["target"], "model"), delegateModelFix)
		}
	case t3ThreadLaunchTool:
		if msg, ok := args["message"].(string); ok {
			return handoff(msg, nil, field(args["modelSelection"], "model"), launchModelFix)
		}
	case t3CreateThreadsTool:
		threads, ok := args["threads"].([]any)
		if !ok {
			break
		}
		for _, th := range threads {
			prompt, ok := field(th, "prompt").(string)
			if !ok {
				continue
			}
			if reason, denied := handoff(prompt, nil, field(field(th, "target"), "model"), createModelFix); denied {
				return reason, true
			}
		}
		return "", false
	case shellTool:
		if command, ok := args["command"].(string); ok {
			return copyCheck(command, in["cwd"], env)
		}
	case writeTool:
		if path, ok := args["file_path"].(string); ok {
			return write(path, args["content"])
		}
	}
	return "", false
}

// field is `v?.name`: the member of an object, nil for anything else.
func field(v any, name string) any {
	m, _ := v.(map[string]any)
	return m[name]
}

func nonEmptyLines(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if line = jsTrim(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// phaseOf is `/^Phase:\s*([a-z]+)/i` on a line, lowercased; "" when it does not match. The JS
// regex is not unicode-aware, so only ASCII letters match case-insensitively.
func phaseOf(line string) string {
	const prefix = "phase:"
	if len(line) < len(prefix) || !strings.EqualFold(line[:len(prefix)], prefix) || !isASCII(line[:len(prefix)]) {
		return ""
	}
	rest := strings.TrimLeftFunc(line[len(prefix):], jsSpace)
	end := 0
	for end < len(rest) && (rest[end] >= 'a' && rest[end] <= 'z' || rest[end] >= 'A' && rest[end] <= 'Z') {
		end++
	}
	return strings.ToLower(rest[:end])
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// rungOf is the rung a handoff runs on: its model override's family, else the rung in its ladder
// or planner agent's name. An override with no known family (fable) defers to that agent; on any
// other agent it is denied.
func rungOf(agentType, model any) string {
	name := ""
	if s, ok := model.(string); ok {
		name = jsLower(s)
	}
	for _, f := range modelFamilyRungs {
		if strings.Contains(name, f[0]) {
			return f[1]
		}
	}
	if s, ok := agentType.(string); ok && s == orchestrator {
		return deepRung
	}
	t := ""
	if agentType != nil {
		t = jsString(agentType)
	}
	if m := ladderAgent.FindStringSubmatch(t); m != nil {
		return m[1]
	}
	return ""
}

func handoff(prompt string, agentType, model any, modelFix string) (string, bool) {
	lines := nonEmptyLines(prompt)
	first, second := "", ""
	if len(lines) > 0 {
		first = lines[0]
	}
	if len(lines) > 1 {
		second = lines[1]
	}
	phase := phaseOf(first)
	allowed, ok := phaseRungs[phase]
	if !ok {
		return "", false
	}
	rung := rungOf(agentType, model)
	if rung != "" && slices.Contains(allowed, rung) {
		return "", false
	}
	review := phase == reviewPhase
	if review && rung == fastRung && second == FastReviewApproval {
		return "", false
	}
	var ran string
	if rung != "" {
		ran = "the " + rung + " rung"
	} else {
		t := "the default agent"
		if agentType != nil {
			t = jsString(agentType)
		}
		ran = "`" + t + "`"
		if jsTruthy(model) {
			ran += ` with model "` + jsString(model) + `"`
		}
	}
	prefix := readAgentPrefix
	if review {
		prefix = reviewAgentPrefix
	}
	agents := make([]string, len(allowed))
	for i, r := range allowed {
		agents[i] = prefix + r
	}
	fast := ""
	if review {
		fast = ` A fast review needs the line "` + FastReviewApproval + `" right under the phase line, and only when the user asked for it.`
	}
	fix := "Use " + strings.Join(agents, " or ") + " without a model override."
	if modelFix != "" {
		fix = modelFix + " to a " + strings.Join(allowed, " or ") + " model."
	}
	return fmt.Sprintf("%s: a `Phase: %s` handoff runs on the %s rung, not %s.\n%s%s",
		Name, phase, strings.Join(allowed, " or "), ran, fix, fast), true
}

// BriefProblems lists what a brief is missing; empty when it is complete.
func BriefProblems(text string) []string {
	lines := strings.Split(text, "\n")
	first := ""
	if ne := nonEmptyLines(text); len(ne) > 0 {
		first = ne[0]
	}
	problems := []string{}
	if !startsWithContinue(first) {
		problems = append(problems, "its first line must be `/continue` or `/continue parallel <n>`")
	}
	var sections []string
	for _, s := range BriefSections {
		if !slices.ContainsFunc(lines, func(line string) bool { return strings.HasPrefix(line, s) }) {
			sections = append(sections, s)
		}
	}
	if len(sections) > 0 {
		problems = append(problems, "missing sections: "+strings.Join(sections, ", "))
	}
	var phases []string
	for _, p := range BriefPhases {
		if !strings.Contains(text, p) {
			phases = append(phases, p)
		}
	}
	if len(phases) > 0 {
		problems = append(problems, "the loop never names "+strings.Join(phases, ", "))
	}
	return problems
}

// startsWithContinue is `/^\/continue(\s|$)/`.
func startsWithContinue(line string) bool {
	rest, ok := strings.CutPrefix(line, continueCommand)
	if !ok {
		return false
	}
	if rest == "" {
		return true
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return jsSpace(r)
}

func notReady(path string, problems []string) string {
	return Name + ": the brief " + path + " is not ready: " + strings.Join(problems, "; ") + ".\nFix it from the template in the brief skill."
}

func write(path string, content any) (string, bool) {
	text, ok := content.(string)
	if !briefPathRE.MatchString(path) || !ok {
		return "", false
	}
	if problems := BriefProblems(text); len(problems) > 0 {
		return notReady(path, problems), true
	}
	return "", false
}

// isClipboard reports whether a command runs a clipboard tool. Behind a wrapper, any later word
// counts, because a wrapper's options may take values (`sudo -u root pbcopy`) that CommandName
// cannot tell apart.
func isClipboard(words shellsplit.Command) bool {
	if clipboardTools[shellsplit.CommandName(words)] {
		return true
	}
	i := slices.IndexFunc(words, func(w shellsplit.Word) bool { return !assignment.MatchString(w.Text) })
	return i >= 0 && wrappers[basename(words[i].Text)] &&
		slices.ContainsFunc(words, func(w shellsplit.Word) bool { return clipboardTools[basename(w.Text)] })
}

// wordRef names one word of a command line: its command (an index into the flattened commands)
// and its position in that command; it stands in for the TS word object's identity.
type wordRef struct{ cmd, word int }

// isCopyForm reports whether the command is only `<clipboard tool> < <brief>` or
// `cat <brief> | <clipboard tool>`. With one pipeline, its commands are the flattened commands.
func isCopyForm(pipelines []shellsplit.Pipeline, commands []shellsplit.Command, briefs []wordRef) bool {
	if len(pipelines) != 1 || len(briefs) != 1 {
		return false
	}
	brief := briefs[0]
	p := pipelines[0]
	if len(p) > 2 {
		return false
	}
	first := p[0]
	if len(p) == 1 {
		return isClipboard(first) && commands[brief.cmd][brief.word].Input && brief.cmd == 0
	}
	reads := 0
	for i, w := range first {
		if w.Output {
			continue
		}
		if reads == 1 && (brief != wordRef{0, i}) {
			return false
		}
		reads++
	}
	return shellsplit.CommandName(first) == catCommand && reads == 2 && isClipboard(p[1])
}

// resolveBriefPath is a brief word's path, resolved against cwd; false when it cannot be.
func resolveBriefPath(text string, cwd any, env Env) (string, bool) {
	if !briefPathRE.MatchString(text) {
		return "", false
	}
	path := text
	if strings.HasPrefix(path, "~/") {
		// Node's os.homedir() falls back to the user database when HOME is empty; agi reads the
		// OS only in internal/paths, and the hook environment always sets HOME, so an empty HOME
		// lets the copy through unchecked instead.
		home := env("HOME")
		if home == "" {
			return "", false
		}
		// text.replace(HOME_TILDE, homedir()) reads `$` patterns in the replacement.
		path = jsReplacement(home, path[1:]) + path[1:]
	}
	if strings.HasPrefix(path, "/") {
		return path, true
	}
	dir, ok := cwd.(string)
	if !ok {
		return "", false
	}
	return joinPath(dir, path), true
}

// copyCheck holds a command that copies to the clipboard and names a brief to the copy alone, so
// nothing in it can write the brief after this check; the brief on disk must then exist and be
// complete (copy() in brief-guard.mjs).
func copyCheck(command string, cwd any, env Env) (string, bool) {
	var pipelines []shellsplit.Pipeline
	for _, p := range shellsplit.Parse(command, parseEnv(command, env)) {
		if slices.ContainsFunc(p, func(c shellsplit.Command) bool { return len(c) > 0 }) {
			pipelines = append(pipelines, p)
		}
	}
	var commands []shellsplit.Command
	for _, p := range pipelines {
		commands = append(commands, p...)
	}
	if !slices.ContainsFunc(commands, isClipboard) {
		return "", false
	}
	var briefs []wordRef
	for ci, words := range commands {
		prints := textCommands[shellsplit.CommandName(words)]
		for wi, w := range words {
			if briefPathRE.MatchString(w.Text) && (w.Input || !prints) {
				briefs = append(briefs, wordRef{ci, wi})
			}
		}
	}
	if len(briefs) == 0 {
		return "", false
	}
	if !isCopyForm(pipelines, commands, briefs) {
		named := make([]string, len(briefs))
		for i, b := range briefs {
			named[i] = commands[b.cmd][b.word].Text
		}
		return Name + ": copy a brief with a command of its own, one brief at a time: " + copyForms +
			" (" + strings.Join(named, ", ") + ").\nThe guard checks the brief on disk before the command runs, so nothing else may run beside the copy.", true
	}
	b := briefs[0]
	path, ok := resolveBriefPath(commands[b.cmd][b.word].Text, cwd, env)
	if !ok {
		return "", false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, syscall.ENOENT) {
			return "", false
		}
		return Name + ": the brief " + path + " does not exist yet.\nWrite it with the Write tool, then copy it.", true
	}
	if problems := BriefProblems(string(data)); len(problems) > 0 {
		return notReady(path, problems), true
	}
	return "", false
}

// parseEnv is the part of env the command can expand: every variable name it mentions.
func parseEnv(command string, env Env) map[string]string {
	vars := map[string]string{}
	for _, m := range variableName.FindAllStringSubmatch(command, -1) {
		if v := env(m[1]); v != "" {
			vars[m[1]] = v
		} else if v, ok := objectPrototype[m[1]]; ok {
			vars[m[1]] = v
		}
	}
	return vars
}

// objectPrototype is what process.env[name] stringifies to for an unset name that
// Object.prototype has, as shell-split.mjs reads it (`process.env[name] || fallback`).
var objectPrototype = map[string]string{
	"constructor":          "function Object() { [native code] }",
	"__proto__":            "[object Object]",
	"__defineGetter__":     "function __defineGetter__() { [native code] }",
	"__defineSetter__":     "function __defineSetter__() { [native code] }",
	"__lookupGetter__":     "function __lookupGetter__() { [native code] }",
	"__lookupSetter__":     "function __lookupSetter__() { [native code] }",
	"hasOwnProperty":       "function hasOwnProperty() { [native code] }",
	"isPrototypeOf":        "function isPrototypeOf() { [native code] }",
	"propertyIsEnumerable": "function propertyIsEnumerable() { [native code] }",
	"toLocaleString":       "function toLocaleString() { [native code] }",
	"toString":             "function toString() { [native code] }",
	"valueOf":              "function valueOf() { [native code] }",
}

// jsReplacement expands the `$` patterns String.prototype.replace reads in a replacement, for a
// match of "~" at the start of the string with no capture groups: `$$` is "$", `$&` the match,
// `$“ the text before it (none), `$'` the text after it; anything else stays as written.
func jsReplacement(repl, after string) string {
	var b strings.Builder
	for i := 0; i < len(repl); i++ {
		if repl[i] != '$' || i+1 == len(repl) {
			b.WriteByte(repl[i])
			continue
		}
		switch repl[i+1] {
		case '$':
			b.WriteByte('$')
		case '&':
			b.WriteByte('~')
		case '`':
		case '\'':
			b.WriteString(after)
		default:
			b.WriteByte('$')
			continue
		}
		i++
	}
	return b.String()
}

// joinPath is Node's path.posix.join(dir, path) for a relative path: joined and normalized.
func joinPath(dir, path string) string {
	if dir == "" {
		return filepath.Clean(path)
	}
	return filepath.Clean(dir + "/" + path)
}

// basename is Node's POSIX path.basename: the last path element, "" for a path of only slashes.
func basename(p string) string {
	end := len(p)
	for end > 0 && p[end-1] == '/' {
		end--
	}
	return p[strings.LastIndexByte(p[:end], '/')+1 : end]
}

// ---------------------------------------------------------------- JavaScript semantics

// jsSpace is JavaScript's whitespace and line terminators, as String.prototype.trim and `\s`
// read them.
func jsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func jsTrim(s string) string { return strings.TrimFunc(s, jsSpace) }

// jsLower is String.prototype.toLowerCase for the cases Go maps differently: U+0130 lowers to
// "i" plus a combining dot above.
func jsLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "\u0130", "i\u0307"))
}

// jsTruthy is JavaScript truthiness for a decoded JSON value.
func jsTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		f, err := x.Float64()
		return err != nil || f != 0
	}
	return true
}

// jsString is String(v) for a decoded JSON value, as a template literal renders it.
func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	case json.Number:
		return jsNumber(x)
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if e != nil {
				parts[i] = jsString(e)
			}
		}
		return strings.Join(parts, ",")
	}
	return "[object Object]"
}

// jsNumber renders a JSON number as JavaScript does once JSON.parse read it.
func jsNumber(n json.Number) string {
	f, err := n.Float64()
	if err != nil {
		// Out of float64 range: JSON.parse makes it ±Infinity.
		if strings.HasPrefix(string(n), "-") {
			return "-Infinity"
		}
		return "Infinity"
	}
	if f == 0 {
		return "0"
	}
	b, _ := json.Marshal(f)
	s := string(b)
	// encoding/json writes exponents as e-07 and e+21; JavaScript writes e-7 and e+21.
	if i := strings.IndexAny(s, "eE"); i >= 0 {
		mant, exp := s[:i], s[i+1:]
		sign := "+"
		if exp[0] == '-' || exp[0] == '+' {
			if exp[0] == '-' {
				sign = "-"
			}
			exp = exp[1:]
		}
		exp = strings.TrimLeft(exp, "0")
		s = mant + "e" + sign + exp
	}
	return s
}

// quote is JSON.stringify for a string.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
