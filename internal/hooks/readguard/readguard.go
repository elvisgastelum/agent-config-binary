// Package readguard is the read guard, a Claude Code PreToolUse hook (Read|Bash) run as
// `agi hook read-guard`. It is a port of assets/read-guard.mjs from agent-config v0.26.0.
//
// It denies whole-file reads of large text files in the main session and tells Claude to
// delegate the question to a ladder read agent, or to read only the range it will edit. The
// ladder-orchestrator subagent is guarded the same way, pointed at `agent-config delegate`
// since a subagent cannot start agents. Other subagents (input carries agent_id) and ranged
// reads (offset/limit) always pass.
//
//	AGENT_CONFIG_MIN_LINES  line threshold (default 350)
//	AGENT_CONFIG_GUARD=off  disable the guard
//
// The pre-rename MODEL_LADDER_* names are honoured as fallbacks. Any unexpected input or error
// lets the call through: the guard never breaks a session, so it always exits 0.
package readguard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Name is the hook name: `agi hook read-guard`.
const Name = "read-guard"

// DefaultMinLines is the line threshold when no setting gives one.
const DefaultMinLines = 350

// orchestrator is the one subagent that orchestrates instead of reading, so it is guarded like
// a main session.
const orchestrator = "ladder-orchestrator"

var nonText = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".bmp": true, ".ico": true, ".pdf": true, ".ipynb": true,
}

var (
	pagers  = map[string]bool{"cat": true, "less": true, "more": true, "bat": true}
	slicers = map[string]bool{"head": true, "tail": true}
)

// Env looks up an environment variable; "" means unset, as in the TS `||`/`??` reads.
type Env func(name string) string

// Run is the hook: it reads the hook JSON from stdin and writes the deny decision to stdout,
// or nothing to let the call through. getwd supplies process.cwd() when the input has no cwd.
// It always returns exit code 0.
func Run(stdin io.Reader, stdout io.Writer, env Env, getwd func() (string, error)) int {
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
	reason, ok := Decide(input, env, getwd)
	if !ok {
		return 0
	}
	_, _ = io.WriteString(stdout, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":`+quote(reason)+`}}`)
	return 0
}

// Decide returns the deny reason for a decoded hook input, and false to let the call through
// (decide() in read-guard.mjs).
func Decide(input any, env Env, getwd func() (string, error)) (string, bool) {
	setting := func(name string) string {
		if v := env("AGENT_CONFIG_" + name); v != "" {
			return v
		}
		return env("MODEL_LADDER_" + name)
	}
	if setting("GUARD") == "off" {
		return "", false
	}
	in, isObject := input.(map[string]any)
	if input == nil {
		// `null.agent_type` throws in TS; the throw lets the call through.
		return "", false
	}
	field := func(m map[string]any, k string) any {
		if m == nil {
			return nil
		}
		return m[k]
	}
	if !isObject {
		in = nil
	}
	isOrchestrator := field(in, "agent_type") == orchestrator
	if (truthy(field(in, "agent_id")) || truthy(field(in, "agent_type"))) && !isOrchestrator {
		return "", false
	}
	minLines := parseInt(setting("MIN_LINES"))
	if math.IsNaN(minLines) || minLines == 0 {
		minLines = DefaultMinLines
	}
	var cwd string
	if s, ok := field(in, "cwd").(string); ok {
		cwd = s
	} else if wd, err := getwd(); err == nil {
		cwd = wd
	} else {
		return "", false
	}
	ti, _ := field(in, "tool_input").(map[string]any)
	var files []string
	switch field(in, "tool_name") {
	case "Read":
		if field(ti, "offset") != nil || field(ti, "limit") != nil {
			return "", false
		}
		if f, ok := field(ti, "file_path").(string); ok {
			files = []string{f}
		}
	case "Bash":
		if c, ok := field(ti, "command").(string); ok {
			files = BashTargets(c, minLines, env)
		}
	}
	for _, file := range files {
		if nonText[strings.ToLower(extname(file))] {
			continue
		}
		path := file
		if !filepath.IsAbs(file) {
			path = resolve(cwd, file, getwd)
		}
		if CountLines(path, minLines) >= minLines {
			via := `Agent tool, subagent_type "ladder-read-fast"`
			if isOrchestrator {
				via = "`agent-config delegate read --runtime claude \"<question>\"`, or `delegate explore` to map unfamiliar code"
			}
			n := formatNumber(minLines)
			return fmt.Sprintf("agent-config: %s has %s+ lines; reading it whole fills the main context. "+
				"To understand it, delegate the question to the ladder-read-fast agent (%s) "+
				"and keep only its answer. To edit it, find the lines with Grep (-n) and Read just that range with offset/limit. "+
				"(Threshold: AGENT_CONFIG_MIN_LINES=%s; AGENT_CONFIG_GUARD=off disables this guard.)", file, n, via, n), true
		}
	}
	return "", false
}

// CountLines counts newlines in path, stopping once cap is reached; a last line without a
// newline counts. It returns -1 when path is not a readable regular file.
func CountLines(path string, limit float64) float64 {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return -1
	}
	f, err := os.Open(path)
	if err != nil {
		return -1
	}
	defer func() { _ = f.Close() }()
	buf := make([]byte, 65536)
	lines := 0
	last := byte('\n')
	for {
		n, err := f.Read(buf)
		if n > 0 {
			for _, b := range buf[:n] {
				if b == '\n' {
					lines++
				}
			}
			last = buf[n-1]
			if float64(lines) >= limit {
				return float64(lines)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return -1
		}
	}
	if last == '\n' {
		return float64(lines)
	}
	return float64(lines + 1)
}

var (
	unsafeShell = regexp.MustCompile("[|;&<>`()]|\\$\\(")
	assignment  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	batRange    = regexp.MustCompile(`^(-r|--line-range)`)
	countFlag   = regexp.MustCompile(`^-n?(\+?)([0-9]+)$`)
	countValue  = regexp.MustCompile(`^(\+?)([0-9]+)$`)
)

// Words splits a simple command into words, honouring quotes and backslashes, with a leading
// ~ or $HOME replaced by HOME. ok is false for anything with substitutions, pipes, redirects
// or chains: those already narrow or post-process the output, so the guard lets them through.
func Words(command string, env Env) (words []string, ok bool) {
	if unsafeShell.MatchString(command) {
		return nil, false
	}
	home := env("HOME")
	out := []string{}
	var cur strings.Builder
	started := false
	var quote rune
	rs := []rune(command)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			} else if c == '\\' && quote == '"' && i+1 < len(rs) {
				i++
				cur.WriteRune(rs[i])
			} else {
				cur.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote = c
			started = true
		case c == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			started = true
		case isJSSpace(c):
			if started {
				out = append(out, cur.String())
			}
			cur.Reset()
			started = false
		default:
			cur.WriteRune(c)
			started = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if started {
		out = append(out, cur.String())
	}
	for i, w := range out {
		out[i] = expandHome(w, home)
	}
	return out, true
}

// BashTargets lists the files a simple `cat`/`head -n N` style command would print whole, or
// none to let it pass.
func BashTargets(command string, minLines float64, env Env) []string {
	tokens, ok := Words(command, env)
	if !ok {
		return []string{}
	}
	for len(tokens) > 0 && assignment.MatchString(tokens[0]) {
		tokens = tokens[1:]
	}
	if len(tokens) == 0 || tokens[0] == "" {
		return []string{}
	}
	prog, tokens := tokens[0], tokens[1:]
	for _, t := range tokens {
		if strings.Contains(t, "$") {
			return []string{}
		}
	}
	if pagers[prog] {
		files := []string{}
		for _, t := range tokens {
			if prog == "bat" && batRange.MatchString(t) {
				return []string{}
			}
		}
		for _, t := range tokens {
			if !strings.HasPrefix(t, "-") {
				files = append(files, t)
			}
		}
		return files
	}
	if !slicers[prog] {
		return []string{}
	}
	// head/tail print 10 lines by default; only a large explicit count reads the file whole.
	count := 10.0
	files := []string{}
	for i := 0; i < len(tokens); i++ {
		t := tokens[i]
		m := countFlag.FindStringSubmatch(t)
		if m == nil && t == "-n" {
			i++
			next := ""
			if i < len(tokens) {
				next = tokens[i]
			}
			m = countValue.FindStringSubmatch(next)
		}
		switch {
		case m != nil:
			if m[1] == "+" {
				count = math.Inf(1)
			} else {
				count, _ = strconv.ParseFloat(m[2], 64)
			}
		case !strings.HasPrefix(t, "-"):
			files = append(files, t)
		}
	}
	if count >= minLines {
		return files
	}
	return []string{}
}

// expandHome replaces a leading ~ or $HOME (or ${HOME}) that ends the word or is followed by
// "/" with home, like the two anchored replaces in words().
func expandHome(w, home string) string {
	if w == "~" || strings.HasPrefix(w, "~/") {
		w = home + w[1:]
	}
	for _, prefix := range []string{"${HOME}", "${HOME", "$HOME}", "$HOME"} {
		if rest, ok := strings.CutPrefix(w, prefix); ok && (rest == "" || rest[0] == '/') {
			return home + rest
		}
	}
	return w
}

// truthy is JavaScript truthiness for a decoded JSON value.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case float64:
		return x != 0
	case json.Number:
		// Out of range is ±Inf (truthy) or 0, as in JavaScript.
		f, _ := strconv.ParseFloat(string(x), 64)
		return f != 0
	case string:
		return x != ""
	}
	return true
}

// parseInt is Number.parseInt(s, 10): leading whitespace, an optional sign and the leading
// decimal digits; NaN when there are none.
func parseInt(s string) float64 {
	s = strings.TrimLeftFunc(s, isJSSpace)
	sign := 1.0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:end], 64)
	return sign * f
}

// formatNumber prints a number the way a JS template literal does, for the integers and
// infinities parseInt can produce.
func formatNumber(f float64) string {
	switch {
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	case math.Abs(f) < 1e21:
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// isJSSpace is the JavaScript \s class.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// extname is node's path.posix.extname.
func extname(p string) string {
	p = strings.TrimRight(p, "/")
	base := p[strings.LastIndex(p, "/")+1:]
	dot := strings.LastIndex(base, ".")
	if dot <= 0 || base == ".." {
		return ""
	}
	return base[dot:]
}

// resolve is node's path.resolve(cwd, file) for a relative file.
func resolve(cwd, file string, getwd func() (string, error)) string {
	p := filepath.Join(cwd, file)
	if !filepath.IsAbs(p) {
		if wd, err := getwd(); err == nil {
			p = filepath.Join(wd, p)
		}
	}
	return p
}

// quote is JSON.stringify for a string: like encoding/json without HTML escaping, and with
// U+2028 and U+2029 left as they are.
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
