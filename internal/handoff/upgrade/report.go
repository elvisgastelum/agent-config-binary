package upgrade

import (
	"fmt"
	"strings"
)

// Report is what a finished take-over tells the user: Out goes to stdout, Err to stderr.
// Each Err element is one message without a trailing newline. When Failed is false, the last
// Out element is the restart notice, printed after the Err messages.
type Report struct {
	Out, Err []string
	Failed   bool
}

// Report builds what a finished take-over tells the user.
func (r Result) Report(tildify func(string) string) Report {
	var rep Report
	if r.Err != nil {
		rep.Failed = true
		rep.Err = append(rep.Err, fmt.Sprintf("error: finish-upgrade failed: %v", r.Err))
		if r.RolledBack && r.RestoreErr == nil {
			rep.Err = append(rep.Err, "Nothing was changed: every file is back as it was, and the TypeScript install still works.")
		}
		if r.RestoreErr != nil {
			rep.Err = append(rep.Err, fmt.Sprintf("error: could not put everything back: %v", r.RestoreErr))
			if r.BackupDir != "" {
				rep.Err = append(rep.Err, fmt.Sprintf("The manifest and configuration from before the run are in %s.", tildify(r.BackupDir)))
			}
		}
		return rep
	}
	var lines []string
	for _, f := range r.Formatted {
		lines = append(lines, "rewrote "+f)
	}
	for _, f := range r.Forgot {
		lines = append(lines, "forgot  "+tildify(f)+" (folder is gone)")
	}
	lines = append(lines, fmt.Sprintf("Applied %d change(s).", len(r.Applied)))
	for _, p := range r.Projects {
		lines = append(lines, "changed "+tildify(p)+" (commit its agent-config files)")
	}
	for _, k := range r.Kept {
		lines = append(lines, "kept    "+tildify(k)+" (you changed it since install; `agi install` updates it and backs up your copy)")
	}
	for _, n := range r.Notes {
		lines = append(lines, "note: "+n)
	}
	if r.BackupDir != "" {
		lines = append(lines, "The manifest and configuration from before the take-over are kept in "+tildify(r.BackupDir)+".")
	}
	for _, p := range r.Checkout.Removed {
		lines = append(lines, "removed "+tildify(p))
	}
	rep.Out = lines
	if r.CheckoutErr != nil {
		rep.Err = append(rep.Err, fmt.Sprintf("error: the TypeScript checkout and wrappers were left: %v", r.CheckoutErr))
		rep.Failed = true
	}
	for _, f := range r.Checkout.Failed {
		rep.Err = append(rep.Err, fmt.Sprintf("error: could not remove %s: %v", tildify(f.Path), f.Err))
		rep.Failed = true
	}
	if cmds := r.Checkout.Commands(); len(cmds) > 0 {
		rep.Err = append(rep.Err, "Run these to finish:\n  "+strings.Join(cmds, "\n  "))
	}
	if !rep.Failed {
		rep.Out = append(rep.Out, "Restart running agent sessions to load the agi hooks.")
	}
	return rep
}
