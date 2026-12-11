package content

import (
	"reflect"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/tiers"
)

// TestNames pins each shared name to its TypeScript literal in src/.
func TestNames(t *testing.T) {
	tests := []struct{ name, got, want string }{
		{"SkillName", SkillName, "model-ladder"},
		{"LadderItem", LadderItem, "model-ladder"},
		{"Scribe", Scribe, "kaneo-scribe"},
		{"CommitWriter", CommitWriter, "commit-writer"},
		{"CommitSkill", CommitSkill, "commit"},
		{"KaneoItem", KaneoItem, "kaneo"},
		{"KaneoSkill", KaneoSkill, "kaneo-work-tracking"},
		{"EpicTitlePrefix", EpicTitlePrefix, "Epic: "},
		{"TouchesLine", TouchesLine, "Touches:"},
		{"WaveRule", WaveRule, "The next wave is every open story with no unfinished blocker; when two of them share an area in their `Touches:` lines, the later one in priority order moves to the following wave."},
		{"Continue", Continue, "continue"},
		{"ParallelWave", ParallelWave, "parallel-wave"},
		{"Brief", Brief, "brief"},
		{"PlansDir", PlansDir, ".plans"},
		{"PlanDB", PlanDB, "plan.sqlite"},
		{"StoreWritePrefix", StoreWritePrefix, "PRAGMA busy_timeout = 5000; PRAGMA foreign_keys = ON;"},
		{"PythonFallback", PythonFallback, "When `sqlite3` is missing, pipe the same statements to `python3 -m sqlite3 <store>` on stdin, never two statements on one line: it runs one statement at a time, so each PRAGMA of the prefix goes on a line of its own."},
		{"T3Server", T3Server, "t3-code"},
		{"T3Gate", T3Gate, "Only when the `t3-code` MCP tools are available (T3 Code also sets `T3CODE_THREAD_ID`) does this apply; otherwise skip it and work exactly as the rest of these instructions say."},
		{"T3SectionHeading", T3SectionHeading, "## In T3 Code"},
		{"T3DelegateTool", T3DelegateTool, "delegate_task"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

func TestToolLists(t *testing.T) {
	if got, want := T3ThreadStartTools(), []string{"t3_thread_launch", "create_threads"}; !reflect.DeepEqual(got, want) {
		t.Errorf("T3ThreadStartTools: got %v, want %v", got, want)
	}
	want := []string{"delegate_task", "t3_thread_launch", "create_threads", "t3_thread_send", "t3_worktree_handoff", "schedule_task", "run_scheduled_task_now"}
	if got := T3LaunchTools(); !reflect.DeepEqual(got, want) {
		t.Errorf("T3LaunchTools: got %v, want %v", got, want)
	}
}

func TestCall(t *testing.T) {
	tests := []struct {
		rt   tiers.Runtime
		want string
	}{
		{tiers.Claude, "the Agent tool with `subagent_type: \"x-agent\"`"},
		{tiers.OpenCode, "the task tool with the `x-agent` agent"},
		{tiers.Codex, "a spawned sub-agent with `x-agent` as its role"},
		{tiers.Pi, "the subagent tool with the `x-agent` agent"},
	}
	for _, tt := range tests {
		t.Run(string(tt.rt), func(t *testing.T) {
			if got := Call(tt.rt, "x-agent"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestPythonFallbackWindows(t *testing.T) {
	if !strings.HasPrefix(PythonFallbackWindows, PythonFallback) {
		t.Errorf("PythonFallbackWindows does not start with PythonFallback: %q", PythonFallbackWindows)
	}
	for _, want := range []string{"Git for Windows", "`py -3 -m sqlite3 <store>`", "forward slashes"} {
		if !strings.Contains(PythonFallbackWindows, want) {
			t.Errorf("PythonFallbackWindows lacks %q", want)
		}
	}
}

func TestStorePythonFallbackAndShellTools(t *testing.T) {
	tests := []struct {
		goos         string
		wantFallback string
		wantTools    []string
	}{
		{"linux", PythonFallback, nil},
		{"darwin", PythonFallback, nil},
		{"windows", PythonFallbackWindows, []string{"PowerShell"}},
	}
	for _, tt := range tests {
		t.Run(tt.goos, func(t *testing.T) {
			old := goos
			goos = tt.goos
			t.Cleanup(func() { goos = old })
			if got := StorePythonFallback(); got != tt.wantFallback {
				t.Errorf("StorePythonFallback: got %q, want %q", got, tt.wantFallback)
			}
			if got := WindowsShellTools(); !reflect.DeepEqual(got, tt.wantTools) {
				t.Errorf("WindowsShellTools: got %v, want %v", got, tt.wantTools)
			}
		})
	}
}
