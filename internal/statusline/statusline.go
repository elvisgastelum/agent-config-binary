// Package statusline renders the Claude Code status line `agi statusline` prints: the line
// the TypeScript CLI's statusline.sh printed for the same status line JSON, without jq.
package statusline

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strings"
)

const (
	yellow  = "\033[1;33m"
	green   = "\033[1;32m"
	cyan    = "\033[36m"
	blue    = "\033[34m"
	red     = "\033[31m"
	magenta = "\033[35m"
	dim     = "\033[2m"
	reset   = "\033[0m"
)

// Run reads the status line JSON from stdin and writes the status line to stdout. It never
// fails on bad input: missing or malformed fields are left out, as statusline.sh left them.
func Run(stdin io.Reader, stdout io.Writer) error {
	input, _ := io.ReadAll(stdin)
	pwd, _ := os.Getwd()
	_, err := io.WriteString(stdout, Render(input, pwd))
	return err
}

// Render is the status line for input, with pwd standing in for the directory when the
// input names none.
func Render(input []byte, pwd string) string {
	// bash's $(cat) drops NUL bytes from the input before jq sees it.
	vals := parseStream(bytes.ReplaceAll(input, []byte{0}, nil))

	dir := query(vals, "workspace", "current_dir")
	if dir == "" {
		dir = query(vals, "cwd")
	}
	model := query(vals, "model", "display_name")
	used := query(vals, "context_window", "used_percentage")
	five := query(vals, "rate_limits", "five_hour", "used_percentage")
	week := query(vals, "rate_limits", "seven_day", "used_percentage")

	name := dir
	if name == "" {
		name = pwd
	}
	out := yellow + "⚡" + green + "➜ " + cyan + basename(name) + reset

	if dir != "" {
		if _, ok := git(dir, "rev-parse", "--is-inside-work-tree"); ok {
			branch, ok := git(dir, "symbolic-ref", "--short", "HEAD")
			if !ok {
				branch, _ = git(dir, "rev-parse", "--short", "HEAD")
			}
			mark := ""
			if st, _ := git(dir, "status", "--porcelain"); st != "" {
				mark = red + "*"
			}
			out += " " + blue + "(" + mark + magenta + " " + branch + blue + ")" + reset
		}
	}

	if model != "" {
		out += " " + dim + "|" + reset + " " + model
	}
	if used != "" {
		out += " " + dim + "|" + reset + " ctx " + roundPercent(used) + "%"
	}
	lim := ""
	if five != "" {
		lim = "5h:" + roundPercent(five) + "%"
	}
	if week != "" {
		lim += " 7d:" + roundPercent(week) + "%"
	}
	if lim != "" {
		out += " " + dim + "|" + reset + " " + strings.TrimPrefix(lim, " ")
	}
	return out
}

// git runs `git -C dir --no-optional-locks args...` and returns its stdout as bash command
// substitution captures it, and whether it exited 0.
func git(dir string, args ...string) (string, bool) {
	cmd := exec.Command("git", append([]string{"-C", dir, "--no-optional-locks"}, args...)...)
	out, err := cmd.Output()
	return strings.TrimRight(strings.ReplaceAll(string(out), "\x00", ""), "\n"), err == nil
}

// basename is `$(basename "$p")` with GNU coreutils: trailing slashes ignored, "/" for a
// path of only slashes, and nothing for an argument basename reads as an option.
func basename(p string) string {
	if p == "" || (strings.HasPrefix(p, "-") && p != "-") {
		return ""
	}
	t := strings.TrimRight(p, "/")
	if t == "" {
		return "/"
	}
	if i := strings.LastIndexByte(t, '/'); i >= 0 {
		t = t[i+1:]
	}
	return strings.TrimRight(t, "\n")
}
