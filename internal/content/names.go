package content

import (
	"runtime"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// Names and texts that more than one item uses. Each comment gives its TypeScript source
// under src/ in the 0.26.0 CLI.

// Scribe is the cheap agent that saves Kaneo tickets (kaneo.ts SCRIBE).
const Scribe = "kaneo-scribe"

// CommitWriter is the agent that drafts one commit title (commit.ts COMMIT_WRITER).
const CommitWriter = "commit-writer"

// CommitSkill is the commit skill's name (commit.ts COMMIT_SKILL).
const CommitSkill = "commit"

// KaneoItem is the catalog item that installs the Kaneo skill, the scribe and the MCP server
// (kaneo.ts KANEO_ITEM).
const KaneoItem = "kaneo"

// KaneoSkill is the work-tracking skill's name (kaneo.ts KANEO_SKILL).
const KaneoSkill = "kaneo-work-tracking"

// EpicTitlePrefix starts the title of an epic: Kaneo has no epic type (kaneo.ts
// EPIC_TITLE_PREFIX).
const EpicTitlePrefix = "Epic: "

// TouchesLine is the story description line naming the areas or paths it changes, so waves
// avoid overlap (kaneo.ts TOUCHES_LINE).
const TouchesLine = "Touches:"

// WaveRule says how the stories of an epic split into waves that can run in parallel
// (kaneo.ts WAVE_RULE).
const WaveRule = "The next wave is every open story with no unfinished blocker; when two of them share an area in their `" + TouchesLine + "` lines, the later one in priority order moves to the following wave."

// Continue is the continue action's name (continue.ts CONTINUE).
const Continue = "continue"

// ParallelWave is the continue argument that builds the next wave of an epic (continue.ts
// PARALLEL_WAVE).
const ParallelWave = "parallel-wave"

// Brief is the brief action's name (brief.ts BRIEF).
const Brief = "brief"

// LadderItem is the catalog item that installs the ladder (the model-ladder skill's name).
const LadderItem = "model-ladder"

// PlansDir is the directory that holds plan stores (planning.ts PLANS_DIR).
const PlansDir = ".plans"

// PlanDB is the file name of a plan's SQLite store (planning.ts PLAN_DB).
const PlanDB = "plan.sqlite"

// StoreWritePrefix starts every write to the store: SQLite checks REFERENCES only on a
// connection that asks, and without a busy timeout a write fails at once while another
// session is writing (planning.ts STORE_WRITE_PREFIX).
const StoreWritePrefix = "PRAGMA busy_timeout = 5000; PRAGMA foreign_keys = ON;"

// PythonFallback tells how to write the store when sqlite3 is missing: python3 -m sqlite3
// runs one statement per execute() (planning.ts PYTHON_FALLBACK).
const PythonFallback = "When `sqlite3` is missing, pipe the same statements to `python3 -m sqlite3 <store>` on stdin, never two statements on one line: it runs one statement at a time, so each PRAGMA of the prefix goes on a line of its own."

// PythonFallbackWindows is PythonFallback with the Windows store commands (RIG-63,
// docs/windows.md "Skills calling sqlite3 or python3"): Git for Windows is required, the Python
// launcher is the third fallback and the store path takes forward slashes.
const PythonFallbackWindows = PythonFallback + " On Windows, Git for Windows is required: run store commands in Git Bash. When `python3` is missing too, pipe them the same way to `py -3 -m sqlite3 <store>`, and write the store path with forward slashes (`C:/repo/.plans/...`)."

// goos is runtime.GOOS; tests set it to render the text of another OS.
var goos = runtime.GOOS

// StorePythonFallback is the store fallback sentence the skills render on this OS:
// PythonFallbackWindows on Windows, PythonFallback (the TypeScript text) everywhere else.
func StorePythonFallback() string {
	if goos == "windows" {
		return PythonFallbackWindows
	}
	return PythonFallback
}

// T3Server is the MCP server T3 Code adds to every session it starts (t3.ts T3_SERVER).
const T3Server = "t3-code"

// T3Gate is the line every T3 section sits behind, so a session outside T3 Code reads it as
// a no-op (t3.ts T3_GATE).
const T3Gate = "Only when the `" + T3Server + "` MCP tools are available (T3 Code also sets `T3CODE_THREAD_ID`) does this apply; otherwise skip it and work exactly as the rest of these instructions say."

// T3SectionHeading heads the T3 Code section (t3.ts T3_SECTION_HEADING).
const T3SectionHeading = "## In T3 Code"

// T3DelegateTool is T3 Code's child-agent tool (t3.ts T3_DELEGATE_TOOL).
const T3DelegateTool = "delegate_task"

// T3ThreadStartTools returns the T3 Code tools that start a thread with a model and a first
// prompt (t3.ts T3_THREAD_START_TOOLS).
func T3ThreadStartTools() []string { return []string{"t3_thread_launch", "create_threads"} }

// T3LaunchTools returns the T3 Code tools that start work in a child agent, another thread,
// a worktree or a scheduled run (t3.ts T3_LAUNCH_TOOLS).
func T3LaunchTools() []string {
	return []string{
		"delegate_task",
		"t3_thread_launch",
		"create_threads",
		"t3_thread_send",
		"t3_worktree_handoff",
		"schedule_task",
		"run_scheduled_task_now",
	}
}

// Call tells a runtime's skill text how to start a named sub-agent (continue.ts CALL).
func Call(runtime tiers.Runtime, agent string) string {
	switch runtime {
	case tiers.Claude:
		return "the Agent tool with `subagent_type: \"" + agent + "\"`"
	case tiers.OpenCode:
		return "the task tool with the `" + agent + "` agent"
	case tiers.Codex:
		return "a spawned sub-agent with `" + agent + "` as its role"
	case tiers.Pi:
		return "the subagent tool with the `" + agent + "` agent"
	}
	return ""
}

// WindowsShellTools are the Claude tools a guard matcher lists after Bash on Windows only: the
// PowerShell tool, whose calls the guards deny while active (RIG-63, docs/windows.md "The shell
// splitter and PowerShell / cmd syntax"). Elsewhere it is empty, so matchers keep the
// TypeScript text.
func WindowsShellTools() []string {
	if goos == "windows" {
		return []string{"PowerShell"}
	}
	return nil
}
