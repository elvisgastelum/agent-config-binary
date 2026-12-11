package tshandoff

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFinishUpgradeCommand(t *testing.T) {
	tests := []struct {
		name   string
		msg    string
		want   string
		wantOK bool
	}{
		{"unix", "Run: /opt/homebrew/bin/agi finish-upgrade --yes", "/opt/homebrew/bin/agi", true},
		{"unix in a sentence", "To finish, run /usr/bin/agi finish-upgrade now.", "/usr/bin/agi", true},
		{"windows exe", `Run C:\Users\me\scoop\apps\agent-config\current\agi.exe finish-upgrade`, `C:\Users\me\scoop\apps\agent-config\current\agi.exe`, true},
		{"windows no extension", `Run C:\tools\agi finish-upgrade`, `C:\tools\agi`, true},
		{"double quoted", `run "/usr/local/bin/agi" finish-upgrade`, "/usr/local/bin/agi", true},
		{"backticked", "run `/usr/bin/agi finish-upgrade`", "/usr/bin/agi", true},
		{"quoted windows", `run "C:\Program Files\x\agi.exe" finish-upgrade`, "", false},
		{"absent", "agent-config installed", "", false},
		{"relative", "run agi finish-upgrade", "", false},
		{"relative with dir", "run bin/agi finish-upgrade", "", false},
		{"other subcommand", "run /usr/bin/agi doctor", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := FinishUpgradeCommand(tt.msg)
			if ok != tt.wantOK || got != tt.want {
				t.Errorf("FinishUpgradeCommand(%q) = %q, %v; want %q, %v", tt.msg, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestHoldsAgentConfig(t *testing.T) {
	empty := t.TempDir()
	if HoldsAgentConfig(empty) {
		t.Error("empty dir holds agent-config")
	}
	for _, name := range []string{"agi", "agent-config", "model-ladder"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o755); err != nil {
			t.Fatal(err)
		}
		if !HoldsAgentConfig(dir) {
			t.Errorf("dir with %s does not hold agent-config", name)
		}
	}
	dangling := t.TempDir()
	if err := os.Symlink("missing", filepath.Join(dangling, "agi")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if !HoldsAgentConfig(dangling) {
		t.Error("dangling agi symlink is not detected")
	}
}
