// Package shellsplit splits shell command lines the way the shell does, for the guard hooks. It is
// a port of the TypeScript CLI's assets/shell-split.mjs and must keep its behaviour.
package shellsplit

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// Word is one word of a command, with quotes removed and escapes and variables resolved.
type Word struct {
	Text string `json:"text"`
	// Output marks the target of an output redirect (`> file`, `2> file`, `&> file`).
	Output bool `json:"output"`
	// Input marks the source of an input redirect (`< file`).
	Input bool `json:"input"`
}

// Command is the words of one command; Pipeline is the commands joined by pipes.
type (
	Command  = []Word
	Pipeline = []Command
)

var (
	// assignment is `NAME=value` before a command: it sets the environment, it is not the name.
	assignment = regexp.MustCompile(`^\w+=`)
	// wrappers run the command after them (with their own options first).
	wrappers = map[string]bool{"command": true, "env": true, "exec": true, "nohup": true, "sudo": true, "time": true}
	// shellVariable is `$NAME`, `${NAME}`, or `${NAME:-default}`.
	shellVariable = regexp.MustCompile(`^\$(?:\{(\w+)(?::?-([^}]*))?\}|(\w+))`)
	// listOperators end a pipeline (`&&` and `||` before `&` and `|`, which they start with).
	listOperators = []string{"&&", "||", ";", "&", "\n"}
	// descriptor is digits written right before a redirect (`2>`): they name the descriptor.
	descriptor = regexp.MustCompile(`^\d+$`)
	// descriptorDuplicate is `&2` or `&1` after a redirect; `>&file` still names a file.
	descriptorDuplicate = regexp.MustCompile(`^&([\d-]+)?`)
)

const (
	singleQuote       = '\''
	doubleQuote       = '"'
	escape            = '\\'
	variableSigil     = '$'
	newline           = "\n"
	pipe              = '|'
	pipeWithErrors    = "|&"
	outputRedirect    = '>'
	inputRedirect     = '<'
	allOutputRedirect = "&>"
	optionPrefix      = "-"
)

// heredocAt reports the length of a `<<` or `<<-` heredoc operator (not the `<<<` here-string) at
// the start of s, or 0.
func heredocAt(s string) int {
	if !strings.HasPrefix(s, "<<") || strings.HasPrefix(s, "<<<") {
		return 0
	}
	if strings.HasPrefix(s, "<<-") {
		return 3
	}
	return 2
}

// isWordBreak reports whether r ends a word without other meaning: whitespace as JavaScript's `\s`
// reads it, and subshell parentheses.
func isWordBreak(r rune) bool {
	switch r {
	case '(', ')', '\t', '\n', '\v', '\f', '\r', ' ', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// Parse splits a command line into pipelines of commands of words, with quotes removed, escapes
// and variables resolved, and each redirect's target marked. Variables expand from env (the
// caller's captured environment; nil means none set); an unset or empty one takes its default.
func Parse(command string, env map[string]string) []Pipeline {
	pipelines := []Pipeline{{Command{}}}
	var heredocs []string
	var word strings.Builder
	var quote byte
	var redirect byte
	delimiterNext := false
	end := func() {
		if word.Len() == 0 {
			return
		}
		if delimiterNext {
			heredocs = append(heredocs, word.String())
		} else {
			p := pipelines[len(pipelines)-1]
			p[len(p)-1] = append(p[len(p)-1], Word{
				Text:   word.String(),
				Output: redirect == outputRedirect,
				Input:  redirect == inputRedirect,
			})
		}
		delimiterNext = false
		redirect = 0
		word.Reset()
	}
	for i := 0; i < len(command); i++ {
		c := command[i]
		rest := command[i:]
		expands := quote != singleQuote
		var variable []string
		if expands && c == variableSigil {
			variable = shellVariable.FindStringSubmatch(rest)
		}
		heredoc := 0
		if quote == 0 && c == inputRedirect {
			heredoc = heredocAt(rest)
		}
		allOutput := quote == 0 && strings.HasPrefix(rest, allOutputRedirect)
		list := ""
		if quote == 0 && !allOutput {
			for _, op := range listOperators {
				if strings.HasPrefix(rest, op) {
					list = op
					break
				}
			}
		}
		switch {
		case variable != nil:
			name, fallback := variable[1], variable[2]
			if name == "" {
				name = variable[3]
			}
			if value := env[name]; value != "" {
				word.WriteString(value)
			} else {
				word.WriteString(fallback)
			}
			i += len(variable[0]) - 1
		case expands && c == escape && i+1 < len(command):
			_, size := utf8.DecodeRuneInString(command[i+1:])
			word.WriteString(command[i+1 : i+1+size])
			i += size
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				word.WriteByte(c)
			}
		case c == singleQuote || c == doubleQuote:
			quote = c
		case allOutput:
			end()
		case heredoc > 0:
			end()
			delimiterNext = true
			i += heredoc - 1
		case list != "":
			end()
			pipelines = append(pipelines, Pipeline{Command{}})
			i += len(list) - 1
			if list == newline {
				i = afterHeredocs(command, i+1, heredocs) - 1
				heredocs = nil
			}
		case c == pipe:
			end()
			last := len(pipelines) - 1
			pipelines[last] = append(pipelines[last], Command{})
			if strings.HasPrefix(rest, pipeWithErrors) {
				i += len(pipeWithErrors) - 1
			}
		case c == outputRedirect || c == inputRedirect:
			if descriptor.MatchString(word.String()) {
				word.Reset()
			}
			end()
			duplicate := descriptorDuplicate.FindStringSubmatch(command[i+1:])
			if duplicate != nil {
				i += len(duplicate[0])
			}
			if duplicate != nil && duplicate[1] != "" {
				redirect = 0
			} else {
				redirect = c
			}
		default:
			r, size := utf8.DecodeRuneInString(rest)
			if isWordBreak(r) {
				end()
			} else {
				word.WriteString(rest[:size])
			}
			i += size - 1
		}
	}
	end()
	return pipelines
}

// afterHeredocs reports where the heredoc bodies starting at from end: each runs through a line
// holding its delimiter, after any leading tabs.
func afterHeredocs(command string, from int, delimiters []string) int {
	at := from
	for _, delimiter := range delimiters {
		for at < len(command) {
			lineEnd := len(command)
			if next := strings.Index(command[at:], newline); next != -1 {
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

// CommandName is a command's name without its directory: its first word that is not an
// environment assignment, a wrapper such as `env` or `sudo`, or a wrapper's option.
func CommandName(words Command) string {
	wrapped := false
	for _, w := range words {
		name := basename(w.Text)
		if assignment.MatchString(w.Text) {
			continue
		}
		if wrappers[name] {
			wrapped = true
		} else if !wrapped || !strings.HasPrefix(w.Text, optionPrefix) {
			return name
		}
	}
	return ""
}

// basename is Node's POSIX path.basename: the last path element, "" for a path of only slashes.
func basename(p string) string {
	end := len(p)
	for end > 0 && p[end-1] == '/' {
		end--
	}
	start := strings.LastIndexByte(p[:end], '/') + 1
	return p[start:end]
}

// CommandBase is a command name reduced for matching: the directory removed on both "/" and
// "\", ASCII letters lowercased, and one trailing ".exe" trimmed, so CMD.EXE under any
// directory is "cmd".
func CommandBase(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	b := []byte(name)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return strings.TrimSuffix(string(b), ".exe")
}

// Opaque reports whether a command runs another shell whose syntax this POSIX splitter does
// not read: its command is powershell, pwsh or cmd (any directory, case, optional ".exe"), or
// a word after the first is "-command" or "/c" (ASCII case-insensitive). Guards that read shell
// commands (planning-guard, brief guard) treat such commands as opaque and deny them while
// active, per docs/windows.md; wiring them into the guards is a separate story.
func Opaque(c Command) bool {
	switch CommandBase(CommandName(c)) {
	case "powershell", "pwsh", "cmd":
		return true
	}
	for i, w := range c {
		if i == 0 {
			continue
		}
		if t := strings.ToLower(w.Text); t == "-command" || t == "/c" {
			return true
		}
	}
	return false
}
