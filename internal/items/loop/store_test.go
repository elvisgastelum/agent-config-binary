package loop

import (
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
	"strings"
)

func TestStoreAccess(t *testing.T) {
	text := StoreAccess("the scribe")
	has := func(want string) {
		t.Helper()
		contains(t, text, want)
	}

	// discovers written stores at the main checkout's absolute path
	if got := StoreGlob(); got != ".plans/*/*/plan.sqlite" {
		t.Errorf("StoreGlob = %q", got)
	}
	has("`" + StoreGlob() + "`")
	has("Resolve the main checkout's root to an absolute path")
	has("`status = 'written'`")

	// orders month folders by year then month, newest first, never as plain text
	if MonthOrderExample != "01-2027, 10-2026, 02-2026" {
		t.Errorf("MonthOrderExample = %q", MonthOrderExample)
	}
	has("order the `MM-yyyy` folders by year, then by month, newest first, never as plain text (01-2027, 10-2026, 02-2026)")

	// takes one match silently and asks among several
	has("One match is taken silently. Several matches ask the user which plan")

	// starts every write with the shared prefix and explains its echo
	has("Start every write with `" + content.StoreWritePrefix + "`")
	has("a leading `5000` line from a write is the busy_timeout prefix echoing, not an error")
	if strings.Contains(text, ".timeout") {
		t.Error("text mentions .timeout")
	}

	// migrates before the first write, including the update at pick
	has("Before the first write to a store, including the status update right after reading the ticket at pick")
	m := StoreMigration
	for _, s := range []string{m.Check, m.AddPRURL, m.EpicsCheck, m.AddEpicPRURL, m.EpicsMergedCheck, m.AddEpicMergedAt} {
		has(s)
	}
	has("CREATE TABLE IF NOT EXISTS ticket_sessions")

	// falls back to python3 -m sqlite3, never two statements on one line
	has(content.PythonFallback)
	has("`python3 -m sqlite3 <store>` on stdin, never two statements on one line")

	// falls back from Kaneo only on an explicit no-such-identifier after whoami
	has("Kaneo answers explicitly that no such identifier exists after `whoami` succeeded")
	has("Any other Kaneo error")
	has("stops the run: report it, never fall back")
	has("When the ID resolves in Kaneo, Kaneo wins")
	has("`plan.tracker` is `kaneo`")
	has("through their `tracker_id`")
	has("the scribe")

	// names the session id rule and the writer that owns its session row
	has("the runtime's session id when the runtime exposes one, otherwise a UUID generated at the start of the run and kept for the whole run")
	has("The session or orchestrator working a ticket writes the store itself, at the absolute path it was given, and owns its `ticket_sessions` row")
	has("Ended sessions never count as active")
}
