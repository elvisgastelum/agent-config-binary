// Package commitguard is the commit guard, a Claude Code PreToolUse hook (Bash) run as
// `agi hook commit-guard`. It is a port of assets/commit-guard.mjs from agent-config v0.26.0.
//
// It denies `git commit` commands whose message is not a single title line: attribution
// trailers, heredocs, -F/--file, a second -m, or a multi-line command. It matches the command
// text with regular expressions only; it does not split it into shell words.
//
// Any unexpected input or error lets the call through: the guard never breaks a session, so it
// always exits 0.
package commitguard

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

// Name is the hook name: `agi hook commit-guard`.
const Name = "commit-guard"

// space is the JavaScript \s class; Go's \s is ASCII only.
const space = `\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var (
	// commit is `git [-C dir | --opt[=value]]... commit`, anywhere in the command (COMMIT).
	commit = regexp.MustCompile(`(^|[^\w-])git([` + space + `]+(-[Cc][` + space + `]+[^` + space + `]+|--[a-z-]+(=[^` + space + `]+)?))*[` + space + `]+commit([` + space + `]|$)`)
	// trailer is TRAILER. The pattern has no letter whose Unicode case folding differs from
	// JavaScript's non-unicode /i, so (?i) matches the same strings.
	trailer = regexp.MustCompile(`(?i)co-authored-by|generated with \[?claude`)
	// messageFile is MESSAGE_FILE.
	messageFile = regexp.MustCompile(`<<|(^|[` + space + `])(-F|--file)([` + space + `=]|$)`)
)

// Run is the hook: it reads the hook JSON from stdin and writes the deny decision to stdout,
// or nothing to let the call through. It always returns exit code 0.
func Run(stdin io.Reader, stdout io.Writer) int {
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
	reason, ok := Decide(input)
	if !ok {
		return 0
	}
	_, _ = io.WriteString(stdout, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":`+quote(reason)+`}}`)
	return 0
}

// Decide returns the deny reason for a decoded hook input, and false to let the call through
// (decide() in commit-guard.mjs).
func Decide(input any) (string, bool) {
	in, _ := input.(map[string]any)
	if in == nil || in["tool_name"] != "Bash" {
		return "", false
	}
	ti, _ := in["tool_input"].(map[string]any)
	command, ok := ti["command"].(string)
	if !ok || !commit.MatchString(command) {
		return "", false
	}
	deny := func(why string) (string, bool) {
		return "commit-guard: " + why + "\nUse a single title line: git commit -m \"type(scope): summary\" (see the commit skill).", true
	}
	switch {
	case trailer.MatchString(command):
		return deny("commit attribution trailers (Co-Authored-By / Generated with Claude Code) are not allowed.")
	case messageFile.MatchString(command):
		return deny("heredocs and -F/--file commit messages are not allowed.")
	case countMessageFlags(command) > 1:
		return deny("multiple -m flags create a commit body.")
	case strings.Contains(command, "\n"):
		return deny("multi-line commit commands are not allowed (the message must be one line).")
	}
	return "", false
}

// countMessageFlags counts the matches of MESSAGE_FLAG,
// /(?<=^|\s)(-[a-zA-Z]*m|--message)(?=[\s=]|$)/g, which Go's regexp cannot express: a word
// that starts the command or follows a space, is `-` plus ASCII letters ending in m or is
// `--message`, and is followed by a space, `=` or the end.
func countMessageFlags(command string) int {
	rs := []rune(command)
	n := 0
	for i := 0; i < len(rs); i++ {
		if rs[i] != '-' || (i > 0 && !isJSSpace(rs[i-1])) {
			continue
		}
		j := i + 1
		for j < len(rs) && isASCIILetter(rs[j]) {
			j++
		}
		end := -1
		if j > i+1 && rs[j-1] == 'm' {
			end = j
		} else if j == i+1 && i+len("--message") <= len(rs) && string(rs[i:i+len("--message")]) == "--message" {
			end = i + len("--message")
		}
		if end < 0 || (end < len(rs) && !isJSSpace(rs[end]) && rs[end] != '=') {
			continue
		}
		n++
		i = end - 1
	}
	return n
}

func isASCIILetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' }

// isJSSpace is the JavaScript \s class.
func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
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
				b.WriteString(`\u00`)
				b.WriteByte("0123456789abcdef"[r>>4])
				b.WriteByte("0123456789abcdef"[r&0xf])
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}
