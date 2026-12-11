package loop

import (
	"github.com/elvisgastelum/agent-config/internal/content"
)

// StoreGlob returns the path of every plan store, one folder per month and per plan (store.ts
// storeGlob).
func StoreGlob() string { return content.PlansDir + "/*/*/" + content.PlanDB }

// WrittenStatus is the plan status the planning action sets once a plan is written; only such
// plans are worked (store.ts WRITTEN_STATUS).
const WrittenStatus = "written"

// MonthOrderExample shows month folders sorted newest first: by year, then by month (store.ts
// MONTH_ORDER_EXAMPLE).
const MonthOrderExample = "01-2027, 10-2026, 02-2026"

// The tables and columns that track who works a ticket and the ticket and epic PRs (store.ts
// SESSIONS_TABLE, PR_URL_COLUMN, EPIC_PR_URL_COLUMN, EPIC_MERGED_AT_COLUMN).
const (
	SessionsTable      = "ticket_sessions"
	PRURLColumn        = "tickets.pr_url"
	EpicPRURLColumn    = "epics.pr_url"
	EpicMergedAtColumn = "epics.merged_at"
)

// SetStatus returns the status write for the ticket `<ID>` (store.ts setStatus).
func SetStatus(status string) string {
	return content.StoreWritePrefix + " UPDATE tickets SET status = '" + status + "' WHERE id = '<ID>';"
}

// SetEpicMerged returns the write that marks the epic `<epic id>` as reported merged, so later
// runs skip it (store.ts setEpicMerged).
func SetEpicMerged() string {
	return content.StoreWritePrefix + " UPDATE epics SET merged_at = datetime('now') WHERE id = '<epic id>';"
}

// StartSession is the session row a session or orchestrator adds when it takes the ticket
// `<ID>` (store.ts START_SESSION).
const StartSession = "INSERT INTO ticket_sessions (ticket_id, session_id, started_at, last_seen_at) VALUES ('<ID>', '<session id>', datetime('now'), datetime('now'));"

// StoreHeading is the heading shared by every action's store section (store.ts STORE_HEADING).
const StoreHeading = "Plan store fallback"

// sessionsSchema is the sessions table; a deleted ticket takes its sessions with it
// (planning.ts SESSIONS_SCHEMA).
const sessionsSchema = `CREATE TABLE IF NOT EXISTS ticket_sessions (
  ticket_id TEXT NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
  session_id TEXT NOT NULL,
  started_at TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  ended_at TEXT,
  PRIMARY KEY (ticket_id, session_id)
);`

// Migration brings a store written before tickets.pr_url, epics.pr_url, epics.merged_at and
// ticket_sessions up to date. SQLite cannot add a column only when it is missing, so the agent
// runs each check first and its add statement when the check returns no row; Sessions is
// idempotent.
type Migration struct {
	Check, AddPRURL, EpicsCheck, AddEpicPRURL, EpicsMergedCheck, AddEpicMergedAt, Sessions string
}

// StoreMigration is the store migration (planning.ts STORE_MIGRATION).
var StoreMigration = Migration{
	Check:            "SELECT 1 FROM pragma_table_info('tickets') WHERE name = 'pr_url';",
	AddPRURL:         "ALTER TABLE tickets ADD COLUMN pr_url TEXT;",
	EpicsCheck:       "SELECT 1 FROM pragma_table_info('epics') WHERE name = 'pr_url';",
	AddEpicPRURL:     "ALTER TABLE epics ADD COLUMN pr_url TEXT;",
	EpicsMergedCheck: "SELECT 1 FROM pragma_table_info('epics') WHERE name = 'merged_at';",
	AddEpicMergedAt:  "ALTER TABLE epics ADD COLUMN merged_at TEXT;",
	Sessions:         sessionsSchema,
}

type storeAccessData struct {
	Scribe, PlansDir, StoreGlob, WrittenStatus, MonthOrderExample string
	StoreWritePrefix, PythonFallback                              string
	Migration                                                     Migration
	EpicPRURLColumn, EpicMergedAtColumn, SessionsTable            string
	PRURLColumn                                                   string
}

// StoreAccess returns the store rules every action renders under its own heading: lookup
// order, discovery, writes, the migration and sessions (store.ts storeAccess).
func StoreAccess(scribe string) string {
	return content.MustRender("loop/store-access.md.tmpl", storeAccessData{
		Scribe: scribe, PlansDir: content.PlansDir, StoreGlob: StoreGlob(),
		WrittenStatus: WrittenStatus, MonthOrderExample: MonthOrderExample,
		StoreWritePrefix: content.StoreWritePrefix, PythonFallback: content.StorePythonFallback(),
		Migration: StoreMigration, EpicPRURLColumn: EpicPRURLColumn,
		EpicMergedAtColumn: EpicMergedAtColumn, SessionsTable: SessionsTable, PRURLColumn: PRURLColumn,
	})
}
