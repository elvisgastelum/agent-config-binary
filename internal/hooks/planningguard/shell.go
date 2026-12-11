package planningguard

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/elvisgastelum/agent-config/internal/shellsplit"
)

// The shell-write rule (commandWrites and the writer checks in planning-guard.mjs). Indexes are
// byte offsets where the TypeScript ones are UTF-16 code units; every character they act on is
// ASCII, so the two agree, except in hasSubshell, which emulates the TypeScript's mix of both.
//
// Accepted residual, as in TypeScript: variables are not expanded (a path holding one counts as
// outside .plans/); interpreter code (python3 -c, node -e, perl, ruby, awk system(), sed's w
// command), build tools and npm scripts (make, vp pack, npm run) and sqlite3 dot-commands such
// as .open and .output can still write outside .plans/, as can SQL such as ATTACH and VACUUM
// INTO on a .plans database; git aliases are not resolved. The skill text and the always-on
// block cover them, not this guard.

// maxDepth bounds nested shells, evals and substitutions; deeper denies.
const maxDepth = 8

// unknownValue stands in for a variable reference: its value is unknown, so a path holding it
// is outside .plans/.
const unknownValue = "\x00var"

// Quote kinds of quoteKinds.
const (
	kindNone   byte = 0
	kindSingle byte = '\''
	kindDouble byte = '"'
	kindEscape byte = '\\'
)

var (
	// assignment is `NAME=value` before a command: it sets the environment, it is not the name.
	assignment = regexp.MustCompile(`^\w+=`)
	// variableReference is `$NAME`, `${...}`, `$1`, `$@`, `$?`...; `$(` is a substitution.
	variableReference = regexp.MustCompile(`^\$(?:\{[^}]*\}|\w+|[@*#?$!-])`)
	// shellVariableName finds every name the command splitter may expand.
	shellVariableName = regexp.MustCompile(`\$\{?(\w+)`)

	negativeMode         = regexp.MustCompile(`^-[rwxXst]+$`)
	sedShortInPlace      = regexp.MustCompile(`^-[^-]*i`)
	curlShortOutput      = regexp.MustCompile(`^-[^-]*[oO]`)
	wgetStdoutCluster    = regexp.MustCompile(`^-[^-]*O-$`)
	wgetOutputCluster    = regexp.MustCompile(`^-[^-]*O$`)
	gitBranchReadLetters = regexp.MustCompile(`^-[arlvi]+$`)
	gitTagReadLetters    = regexp.MustCompile(`^-[lni0-9]+$`)
	pythonName           = regexp.MustCompile(`^python[0-9.]*$`)
	pythonModuleCluster  = regexp.MustCompile(`^-[A-Za-z]*m$`)
	pythonSqliteCluster  = regexp.MustCompile(`^-[A-Za-z]*msqlite3$`)
	shellCommandOption   = regexp.MustCompile(`^-[^-]*c`)
)

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

var (
	// nonFileTargets are redirect targets that are not files on disk.
	nonFileTargets = set("/dev/null", "/dev/stdout", "/dev/stderr", "/dev/tty")
	// cdCommands change the working directory for the commands after them.
	cdCommands = set("cd", "pushd")
	// substitutionOpeners start a command substitution.
	substitutionOpeners = []string{"$(", "<(", ">("}
	// reservedWords only shape control flow: they are skipped before the command name.
	reservedWords = set("{", "}", "!", "if", "then", "else", "elif", "fi", "do", "done",
		"while", "until", "case", "esac", "in", "function")
	// loopHeadWords: `for NAME in LIST` and `select NAME in LIST` are loop heads, the list is data.
	loopHeadWords = set("for", "select")
	// wrappers run the command after them (shell-split's WRAPPERS plus the guard's own).
	wrappers = set("command", "env", "exec", "nohup", "sudo", "time",
		"timeout", "nice", "doas", "stdbuf", "ionice", "caffeinate")
	// wrapperValueOptions are wrapper options that take the next word as their value.
	wrapperValueOptions = map[string]map[string]bool{
		"sudo":       set("-u", "-g"),
		"env":        set("-u"),
		"nice":       set("-n"),
		"doas":       set("-u"),
		"timeout":    set("-s", "-k"),
		"stdbuf":     set("-i", "-o", "-e"),
		"ionice":     set("-c", "-n"),
		"caffeinate": set("-t", "-w"),
	}
	// operandWrappers' first operand is not the command (`timeout DURATION command`).
	operandWrappers = set("timeout")
	// xargsValueOptions take the next word as their value.
	xargsValueOptions = set("-I", "-n", "-P", "-L", "-d", "-s", "-E")
	// curlOutputOptions write a file.
	curlOutputOptions = set("--output", "--remote-name", "--remote-name-all")
	// gitValueOptions are git global options that take the next word as their value.
	gitValueOptions = set("-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env")
	// GitWriteSubcommands write the working tree.
	GitWriteSubcommands = set("apply", "clean", "mv", "restore", "rm")
	// GitHistorySubcommands change history, branches or the checked-out tree in every form.
	GitHistorySubcommands = set("commit", "push", "pull", "merge", "rebase", "cherry-pick",
		"revert", "am", "reset", "checkout", "switch", "update-ref", "symbolic-ref",
		"filter-branch", "replace")
	gitStashReads    = set("list", "show")
	gitWorktreeReads = set("list")
	gitListOptions   = set("--list", "-l")
	// gitListingLongOptions are the only long options `git branch` and `git tag` may take.
	gitListingLongOptions = []string{"--list", "--contains", "--no-contains", "--merged",
		"--no-merged", "--points-at", "--sort", "--format", "--column", "--no-column", "--color",
		"--no-color", "--ignore-case"}
	gitBranchReadLongOptions = set(append(slices.Clone(gitListingLongOptions),
		"--all", "--remotes", "--verbose", "--show-current", "--abbrev", "--no-abbrev")...)
	gitTagReadLongOptions = set(gitListingLongOptions...)
	// gitListValueOptions are listing options that take the next word as their value.
	gitListValueOptions = set("--contains", "--no-contains", "--merged", "--no-merged",
		"--points-at", "--sort", "--format")
	// sqliteValueOptions take the next word as their value (single- or double-dash spelling).
	sqliteValueOptions = func() map[string]bool {
		m := map[string]bool{}
		for _, name := range []string{"cmd", "init", "separator", "newline", "nullvalue", "vfs",
			"mmap", "maxsize", "lookaside", "pagecache", "heap"} {
			m["-"+name], m["--"+name] = true, true
		}
		return m
	}()
	installSubcommands = set("install", "i", "add", "ci", "remove", "rm", "uninstall", "un",
		"update", "upgrade", "up", "link", "sync")
	// bareInstallManagers install with no subcommand.
	bareInstallManagers = set("yarn", "bun")
	findWriteActions    = set("-delete", "-fprint", "-fprint0", "-fprintf", "-fls")
	findExecActions     = set("-exec", "-execdir", "-ok", "-okdir")
)

// where is the folder the next command runs in; known is false once it cannot be known.
type where struct {
	dir   string
	known bool
}

func known(dir string) where { return where{dir: dir, known: true} }

// writer is the check of a command that can write: "" passes, otherwise the deny detail.
type writer func(g *Guard, args []string, cwd where, depth int) string

// detailIf is the TypeScript `true` verdict: a write outside .plans/.
func detailIf(writes bool) string {
	if writes {
		return ShellWriteDetail
	}
	return ""
}

// shellWriteCommands are the commands that can write, by name (SHELL_WRITE_COMMANDS).
var shellWriteCommands map[string]writer

func init() {
	shellWriteCommands = map[string]writer{
		"patch": func(*Guard, []string, where, int) string { return ShellWriteDetail },
		"sed": func(_ *Guard, args []string, _ where, _ int) string {
			return detailIf(slices.ContainsFunc(args, func(a string) bool {
				return a == "--in-place" || strings.HasPrefix(a, "--in-place=") || sedShortInPlace.MatchString(a)
			}))
		},
		"dd": func(_ *Guard, args []string, _ where, _ int) string {
			return detailIf(slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "of=") }))
		},
		"curl": func(_ *Guard, args []string, _ where, _ int) string {
			return detailIf(slices.ContainsFunc(args, func(a string) bool {
				return curlOutputOptions[a] || strings.HasPrefix(a, "--output=") || curlShortOutput.MatchString(a)
			}))
		},
		"wget":    wgetWrites,
		"git":     gitWrites,
		"sqlite3": sqliteWrites,
		"python":  pythonWrites,
		"eval": func(g *Guard, args []string, cwd where, depth int) string {
			script := strings.Join(args, " ")
			if strings.Contains(script, unknownValue) {
				return ShellWriteDetail
			}
			return g.commandWrites(script, cwd, depth+1)
		},
		"xargs": xargsWrites,
		"find":  findWrites,
	}
	for _, name := range []string{"tee", "cp", "mv", "rm", "rmdir", "mkdir", "touch", "ln",
		"install", "truncate", "unlink", "rsync"} {
		shellWriteCommands[name] = writesPaths
	}
	for _, name := range []string{"chmod", "chown"} {
		shellWriteCommands[name] = writesPathsAfterMode
	}
	for _, name := range []string{"npm", "pnpm", "yarn", "bun", "vp", "pip", "pip3", "pipx", "uv",
		"brew", "apt", "apt-get", "dnf", "yum", "gem", "cargo", "go", "composer"} {
		shellWriteCommands[name] = managerWrites(name)
	}
	for _, name := range []string{"sh", "bash", "zsh", "dash", "ksh"} {
		shellWriteCommands[name] = shellWrites
	}
}

// writerFor is the writer check for a command name: a python interpreter name (python3.12)
// resolves to the python check.
func writerFor(name string) writer {
	if w := windowsWriter(name); w != nil {
		return w
	}
	if pythonName.MatchString(name) {
		return shellWriteCommands["python"]
	}
	return shellWriteCommands[name]
}

// operands are the non-option words of a command.
func operands(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}

// outsidePlans reports whether path is not under .plans/; a relative path is outside once the
// folder is unknown.
func (g *Guard) outsidePlans(path string, cwd where) bool {
	if strings.Contains(path, unknownValue) {
		return true
	}
	if !cwd.known {
		if windowsFS {
			placed, ok := windowsPath(path)
			return !ok || !filepath.IsAbs(placed) || !g.UnderPlans(placed, g.processCwd())
		}
		return !strings.HasPrefix(path, "/") || !g.UnderPlans(path, g.processCwd())
	}
	return !g.UnderPlans(path, cwd.dir)
}

func writesPaths(g *Guard, args []string, cwd where, _ int) string {
	return detailIf(slices.ContainsFunc(operands(args), func(p string) bool { return g.outsidePlans(p, cwd) }))
}

// writesPathsAfterMode is chmod / chown: the mode or owner is not a path, so it is left out.
func writesPathsAfterMode(g *Guard, args []string, cwd where, depth int) string {
	mode := slices.IndexFunc(args, func(a string) bool {
		return negativeMode.MatchString(a) || !strings.HasPrefix(a, "-")
	})
	rest := make([]string, 0, len(args))
	for i, a := range args {
		if i != mode {
			rest = append(rest, a)
		}
	}
	return writesPaths(g, rest, cwd, depth)
}

// firstOperand is the index of the first word from `from` that is not an option, skipping the
// values of valueOptions; -1 when none.
func firstOperand(words []string, from int, valueOptions map[string]bool) int {
	for i := from; i < len(words); i++ {
		if !strings.HasPrefix(words[i], "-") {
			return i
		}
		if valueOptions[words[i]] {
			i++
		}
	}
	return -1
}

// wgetWrites: wget prints to stdout only with `-O -`, `-O-`, `-qO-` or `--output-document=-`.
func wgetWrites(_ *Guard, args []string, _ where, _ int) string {
	for i, a := range args {
		if a == "--output-document=-" || wgetStdoutCluster.MatchString(a) ||
			(wgetOutputCluster.MatchString(a) && i+1 < len(args) && args[i+1] == "-") {
			return ""
		}
	}
	return ShellWriteDetail
}

// gitCreates reports whether args (after `git branch` / `git tag`) create, change or delete:
// any option outside the read set, an unknown word, or an operand without a list option.
func gitCreates(args []string, readLong map[string]bool, readLetters *regexp.Regexp) bool {
	listed, operandSeen := false, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.Contains(arg, unknownValue) {
			return true
		}
		switch {
		case strings.HasPrefix(arg, "--"):
			name, _, hasValue := strings.Cut(arg, "=")
			if !readLong[name] {
				return true
			}
			if gitListOptions[name] {
				listed = true
			}
			if gitListValueOptions[name] && !hasValue {
				i++
			}
		case strings.HasPrefix(arg, "-"):
			if !readLetters.MatchString(arg) {
				return true
			}
			if strings.Contains(arg, "l") {
				listed = true
			}
		default:
			operandSeen = true
		}
	}
	return operandSeen && !listed
}

func gitWrites(_ *Guard, args []string, _ where, _ int) string {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.Contains(arg, unknownValue) {
			return GitWriteDetail
		}
		if gitValueOptions[arg] {
			i++
			continue
		}
		if strings.HasPrefix(arg, "-") {
			continue
		}
		rest := args[i+1:]
		first := ""
		if len(rest) > 0 {
			first = rest[0]
		}
		switch {
		case GitWriteSubcommands[arg]:
			return ShellWriteDetail
		case GitHistorySubcommands[arg]:
			return GitWriteDetail
		case arg == "branch":
			if gitCreates(rest, gitBranchReadLongOptions, gitBranchReadLetters) {
				return GitWriteDetail
			}
		case arg == "tag":
			if gitCreates(rest, gitTagReadLongOptions, gitTagReadLetters) {
				return GitWriteDetail
			}
		case arg == "stash":
			if len(rest) == 0 || !gitStashReads[first] {
				return GitWriteDetail
			}
		case arg == "worktree":
			if len(rest) == 0 || !gitWorktreeReads[first] {
				return GitWriteDetail
			}
		}
		return ""
	}
	return ""
}

// sqliteWrites: sqlite3 writes unless its database (the first operand) is a file under .plans/;
// sqlite3 opens `file:` URIs, which can name any path.
func sqliteWrites(g *Guard, args []string, cwd where, _ int) string {
	at := firstOperand(args, 0, sqliteValueOptions)
	return detailIf(at == -1 || hasFoldedPrefix(args[at], "file:") || g.outsidePlans(args[at], cwd))
}

// hasFoldedPrefix is s.toLowerCase().startsWith(prefix) for an ASCII lower-case prefix: only
// ASCII letters lower to ASCII letters (U+212A KELVIN SIGN aside, which no prefix here holds).
func hasFoldedPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) && isASCII(s[:len(prefix)])
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// pythonWrites: `python -m sqlite3 <db>` gets the sqlite3 database check; any other python
// invocation passes.
func pythonWrites(g *Guard, args []string, cwd where, depth int) string {
	for i, a := range args {
		if pythonSqliteCluster.MatchString(a) {
			return sqliteWrites(g, args[i+1:], cwd, depth)
		}
		if pythonModuleCluster.MatchString(a) && i+1 < len(args) && args[i+1] == "sqlite3" {
			return sqliteWrites(g, args[i+2:], cwd, depth)
		}
	}
	return ""
}

func managerWrites(name string) writer {
	return func(_ *Guard, args []string, _ where, _ int) string {
		words := operands(args)
		if len(words) == 0 {
			return detailIf(bareInstallManagers[name])
		}
		return detailIf(slices.ContainsFunc(words, func(w string) bool { return installSubcommands[w] }))
	}
}

func shellWrites(g *Guard, args []string, cwd where, depth int) string {
	at := slices.IndexFunc(args, shellCommandOption.MatchString)
	if at == -1 || at+1 >= len(args) {
		return ""
	}
	script := args[at+1]
	if strings.Contains(script, unknownValue) {
		return ShellWriteDetail
	}
	return g.commandWrites(script, cwd, depth+1)
}

// runsWriter is the verdict of the command in words; extra are operands the caller appends
// (xargs input).
func (g *Guard) runsWriter(words []string, cwd where, depth int, extra ...string) string {
	name, args, ok := commandWords(words)
	if !ok {
		return ""
	}
	w := writerFor(name)
	if w == nil {
		return ""
	}
	return w(g, append(slices.Clone(args), extra...), cwd, depth)
}

// xargsWrites: xargs runs the first non-option word with unknown operands appended.
func xargsWrites(g *Guard, args []string, cwd where, depth int) string {
	at := firstOperand(args, 0, xargsValueOptions)
	if at == -1 {
		return ""
	}
	return g.runsWriter(args[at:], cwd, depth, unknownValue)
}

func findWrites(g *Guard, args []string, cwd where, depth int) string {
	if slices.ContainsFunc(args, func(a string) bool { return findWriteActions[a] }) {
		return ShellWriteDetail
	}
	for i, a := range args {
		if findExecActions[a] {
			if verdict := g.runsWriter(args[i+1:], cwd, depth); verdict != "" {
				return verdict
			}
		}
	}
	return ""
}

// commandWords is a command's name and arguments, past assignments, control-flow words and
// wrappers (with their options); false for a loop head or no command. The first non-option
// word after a wrapper is the command.
func commandWords(words []string) (string, []string, bool) {
	for i := 0; i < len(words); i++ {
		text := words[i]
		name := commandName(text)
		if assignment.MatchString(text) || reservedWords[text] {
			continue
		}
		if loopHeadWords[text] {
			return "", nil, false
		}
		if !wrappers[name] {
			return name, words[i+1:], true
		}
		operand := firstOperand(words, i+1, wrapperValueOptions[name])
		if operand == -1 {
			operand = len(words)
		}
		i = operand - 1
		if operandWrappers[name] {
			i++
		}
	}
	return "", nil, false
}

// closingParen is the index of the `)` closing the `(` before from, or the end of the text.
func closingParen(text string, from int) int {
	depth := 1
	for i := from; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(text)
}

// heredocOperator is the length of a `<<` or `<<-` operator (not the `<<<` here-string) at the
// start of s, or 0.
func heredocOperator(s string) int {
	if !strings.HasPrefix(s, "<<") || strings.HasPrefix(s, "<<<") {
		return 0
	}
	if strings.HasPrefix(s, "<<-") {
		return 3
	}
	return 2
}

// isLineTerminator is what JavaScript's `.` does not match.
func isLineTerminator(r rune) bool {
	return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029
}

// heredocDelimiter is HEREDOC_DELIMITER,
// /^[ \t]*(?:(["'])(.*?)\1|(\\)?([^\s"'();&|<>]+))/: the delimiter word after `<<`, and
// whether it is quoted ('EOF', "EOF", \EOF: the body never expands).
func heredocDelimiter(s string) (delimiter string, quoted, ok bool) {
	k := 0
	for k < len(s) && (s[k] == ' ' || s[k] == '\t') {
		k++
	}
	if k == len(s) {
		return "", false, false
	}
	if q := s[k]; q == '\'' || q == '"' {
		for j, r := range s[k+1:] {
			if r == rune(q) {
				return s[k+1 : k+1+j], true, true
			}
			if isLineTerminator(r) {
				break
			}
		}
		return "", false, false
	}
	word := func(from int) string {
		end := from
		for end < len(s) {
			r, size := utf8.DecodeRuneInString(s[end:])
			if isJSSpace(r) || strings.ContainsRune(`"'();&|<>`, r) {
				break
			}
			end += size
		}
		return s[from:end]
	}
	if s[k] == '\\' {
		if w := word(k + 1); w != "" {
			return w, true, true
		}
	}
	if w := word(k); w != "" {
		return w, false, true
	}
	return "", false, false
}

// afterHeredocs is where the heredoc bodies starting at from end: each runs through a line
// holding its delimiter, after any leading tabs.
func afterHeredocs(command string, from int, delimiters []string) int {
	at := from
	for _, delimiter := range delimiters {
		for at < len(command) {
			lineEnd := len(command)
			if next := strings.IndexByte(command[at:], '\n'); next != -1 {
				lineEnd = at + next
			}
			line := strings.TrimLeft(command[at:lineEnd], "\t")
			at = lineEnd + 1
			if line == delimiter {
				break
			}
		}
	}
	return min(at, len(command))
}

// quoteKinds is the quoting around each byte: the single or double quote it sits in,
// kindEscape for a backslash-escaped one, kindNone outside quotes. Heredoc bodies count as
// single-quoted when the delimiter is quoted (nothing expands) and as double-quoted otherwise.
func quoteKinds(command string) []byte {
	kinds := make([]byte, len(command))
	type pendingDoc struct {
		delimiter string
		quoted    bool
	}
	var pending []pendingDoc
	quote := kindNone
	for i := 0; i < len(command); i++ {
		c := command[i]
		kinds[i] = quote
		switch {
		case quote == kindSingle:
			if c == '\'' {
				quote = kindNone
			}
		case c == '\\':
			if i+1 < len(command) {
				i++
				kinds[i] = kindEscape
			}
		case c == '\'' && quote == kindNone:
			quote = kindSingle
		case c == '"':
			if quote != kindNone {
				quote = kindNone
			} else {
				quote = kindDouble
			}
		case quote == kindNone && c == '<' && heredocOperator(command[i:]) > 0:
			op := heredocOperator(command[i:])
			if delimiter, quoted, ok := heredocDelimiter(command[i+op:]); ok {
				pending = append(pending, pendingDoc{delimiter, quoted})
			}
			i += op - 1
		case quote == kindNone && c == '\n' && len(pending) > 0:
			at := i + 1
			for _, doc := range pending {
				end := afterHeredocs(command, at, []string{doc.delimiter})
				fill := kindDouble
				if doc.quoted {
					fill = kindSingle
				}
				for j := at; j < end; j++ {
					kinds[j] = fill
				}
				at = end
			}
			pending = nil
			i = at - 1
		}
	}
	return kinds
}

// substitution is one `$( )`, backtick, `<( )` or `>( )` substitution: its span and body.
type substitution struct {
	from, to int
	body     string
}

// substitutions are the substitutions outside single quotes (double quotes still run them),
// nested ones included.
func substitutions(command string, kinds []byte) []substitution {
	var found []substitution
	for i := 0; i < len(command); i++ {
		if kinds[i] == kindSingle || kinds[i] == kindEscape {
			continue
		}
		if command[i] == '`' {
			end := i + 1
			for end < len(command) && command[end] != '`' {
				if command[end] == '\\' {
					end += 2
				} else {
					end++
				}
			}
			found = append(found, substitution{from: i, to: end + 1, body: command[i+1 : min(end, len(command))]})
			i = end
			continue
		}
		opener := ""
		for _, open := range substitutionOpeners {
			if strings.HasPrefix(command[i:], open) {
				opener = open
				break
			}
		}
		if opener == "" {
			continue
		}
		start := i + len(opener)
		end := closingParen(command, start)
		found = append(found, substitution{from: i, to: end + 1, body: command[start:end]})
		i = start - 1
	}
	return found
}

// hasSubshell reports whether a `(` outside quotes opens a subshell (not a substitution), where
// a `cd` does not last. It keeps a quirk of the TypeScript, which walks the command by code
// point but reads the quote kind and the character before at that ordinal as a UTF-16 index,
// so characters outside the BMP shift what it reads.
func hasSubshell(command string, kinds []byte) bool {
	var unitKinds []byte
	var units []uint16
	var points []rune
	for b, r := range command {
		points = append(points, r)
		if r >= 0x10000 {
			hi, lo := utf16.EncodeRune(r)
			units = append(units, uint16(hi), uint16(lo))
			unitKinds = append(unitKinds, kinds[b], kinds[b+1])
		} else {
			units = append(units, uint16(r))
			unitKinds = append(unitKinds, kinds[b])
		}
	}
	for i, c := range points {
		if c != '(' || unitKinds[i] != kindNone {
			continue
		}
		if i == 0 || (units[i-1] != '$' && units[i-1] != '<' && units[i-1] != '>') {
			return true
		}
	}
	return false
}

// maskUnknowns replaces each variable reference outside single quotes and each outermost
// substitution with unknownValue: the guard cannot know either value (substitution bodies are
// checked on their own).
func maskUnknowns(command string, kinds []byte, found []substitution) string {
	starts := make(map[int]substitution, len(found))
	for _, sub := range found {
		if _, dup := starts[sub.from]; !dup {
			starts[sub.from] = sub
		}
	}
	var b strings.Builder
	for i := 0; i < len(command); i++ {
		if sub, ok := starts[i]; ok {
			b.WriteString(unknownValue)
			i = min(sub.to, len(command)) - 1
			continue
		}
		if command[i] == '$' && kinds[i] != kindSingle && kinds[i] != kindEscape {
			if m := variableReference.FindString(command[i:]); m != "" {
				b.WriteString(unknownValue)
				i += len(m) - 1
				continue
			}
		}
		b.WriteByte(command[i])
	}
	return b.String()
}

// leadingWord is the first word that is not an assignment or control-flow word (`case` and
// `esac` count).
func leadingWord(words []string) string {
	for _, text := range words {
		if !assignment.MatchString(text) && (text == "case" || text == "esac" || !reservedWords[text]) {
			return text
		}
	}
	return ""
}

// changeDir is the folder after `cd dir`; unknown when it cannot be known.
func (g *Guard) changeDir(args []string, cwd where) where {
	ops := operands(args)
	if !cwd.known || len(ops) == 0 {
		return where{}
	}
	dir := ops[0]
	if dir == "-" || strings.HasPrefix(dir, "~") || strings.Contains(dir, unknownValue) {
		return where{}
	}
	dir, ok := windowsPath(dir)
	if !ok {
		return where{}
	}
	return known(g.resolve(cwd.dir, dir))
}

// inheritedEnv is what Node's process.env gives, as a string, for the Object.prototype names
// when no such variable is set: the TypeScript splitter reads process.env[name], so an unset
// ${toString} expands to the function's source text.
var inheritedEnv = map[string]string{
	"constructor":          "function () { [native code] }",
	"__defineGetter__":     "function __defineGetter__() { [native code] }",
	"__defineSetter__":     "function __defineSetter__() { [native code] }",
	"hasOwnProperty":       "function hasOwnProperty() { [native code] }",
	"__lookupGetter__":     "function __lookupGetter__() { [native code] }",
	"__lookupSetter__":     "function __lookupSetter__() { [native code] }",
	"isPrototypeOf":        "function isPrototypeOf() { [native code] }",
	"propertyIsEnumerable": "function propertyIsEnumerable() { [native code] }",
	"toString":             "function toString() { [native code] }",
	"valueOf":              "function valueOf() { [native code] }",
	"toLocaleString":       "function toLocaleString() { [native code] }",
	"__proto__":            "[object Object]",
}

// splitEnv is the environment the command splitter expands variables from: every name the
// command could reference, looked up through the host as process.env would read it.
func (g *Guard) splitEnv(command string) map[string]string {
	env := map[string]string{}
	for _, m := range shellVariableName.FindAllStringSubmatch(command, -1) {
		name := m[1]
		if _, done := env[name]; done {
			continue
		}
		if env[name] = g.host.Env(name); env[name] == "" {
			env[name] = inheritedEnv[name]
		}
	}
	return env
}

type memoKey struct {
	command string
	cwd     where
	depth   int
}

// commandWrites is the detail to deny with when running command from cwd writes; "" when it
// passes. Results are cached per run: the same text, folder and depth always give the same
// verdict, and nested substitutions would otherwise be checked once per enclosing level.
func (g *Guard) commandWrites(command string, cwd where, depth int) string {
	key := memoKey{command, cwd, depth}
	if verdict, ok := g.memo[key]; ok {
		return verdict
	}
	verdict := g.checkCommand(command, cwd, depth)
	g.memo[key] = verdict
	return verdict
}

func (g *Guard) checkCommand(command string, cwd where, depth int) string {
	if depth > maxDepth {
		return ShellWriteDetail
	}
	kinds := quoteKinds(command)
	found := substitutions(command, kinds)
	for _, sub := range found {
		if inner := g.commandWrites(sub.body, cwd, depth+1); inner != "" {
			return inner
		}
	}
	subshell := hasSubshell(command, kinds)
	inCase := false
	here := cwd
	masked := maskUnknowns(command, kinds, found)
	for _, pipeline := range shellsplit.Parse(masked, g.splitEnv(masked)) {
		for _, words := range pipeline {
			if onWindows() && opaqueWindows(words) {
				return OpaqueShellDetail
			}
			for _, w := range words {
				if w.Output && !nonFileTargets[w.Text] && g.outsidePlans(w.Text, here) {
					return ShellWriteDetail
				}
			}
			var texts []string
			for _, w := range words {
				if !w.Output && !w.Input {
					texts = append(texts, w.Text)
				}
			}
			switch leadingWord(texts) {
			case "case":
				inCase = true
			case "esac":
				inCase = false
			}
			// Inside a case, or after a `{` that opens a function body, any word may start a
			// command.
			if inCase || (len(texts) > 1 && slices.Contains(texts[1:], "{")) {
				for k := range texts {
					if verdict := g.runsWriter(texts[k:], here, depth); verdict != "" {
						return verdict
					}
				}
			}
			name, args, ok := commandWords(texts)
			if !ok {
				continue
			}
			// A cd inside a subshell would not last, so with any subshell the folder is unknown:
			// `(cd .plans && rm x)` is denied on purpose.
			if (cdCommands[name] || name == "popd") && foldedName(texts, args, name) {
				// Bash builtins are case-sensitive: CD or cd.exe does not move the shell, so
				// the guard cannot tell the folder.
				here = where{}
			} else if cdCommands[name] {
				if subshell {
					here = where{}
				} else {
					here = g.changeDir(args, here)
				}
			} else if name == "popd" {
				here = where{}
			}
			if w := writerFor(name); w != nil {
				if verdict := w(g, args, here, depth); verdict != "" {
					return verdict
				}
			}
		}
	}
	return ""
}
