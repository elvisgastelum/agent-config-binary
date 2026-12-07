package app

import (
	"fmt"
	"strings"
)

// StatusText is the text `agi status` prints for entries; the CLI and the TUI both print it.
func StatusText(entries []StatusEntry, tildify func(string) string) string {
	if len(entries) == 0 {
		return "Nothing installed."
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, fmt.Sprintf("%-8s %-9s %s  %s",
			e.State, e.Record.Runtime, e.Record.Label, tildify(e.Record.Path)))
	}
	return strings.Join(lines, "\n")
}

// DoctorText is the text `agi doctor` prints for checks; the CLI and the TUI both print it.
func DoctorText(checks []Check) string {
	lines := make([]string, 0, len(checks))
	for _, c := range checks {
		mark := "warn"
		if c.OK {
			mark = "ok  "
		}
		lines = append(lines, fmt.Sprintf("%s %-18s %s", mark, c.Name, c.Detail))
	}
	return strings.Join(lines, "\n")
}
