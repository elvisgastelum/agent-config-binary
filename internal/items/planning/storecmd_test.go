package planning_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
	pl "github.com/elvisgastelum/agent-config/internal/items/planning"
)

// TestStoreCommands runs the store commands the skills tell an agent to use against PlanSchema()
// on the running OS: sqlite3, then python3, python and py as the fallbacks (RIG-63). A tool that
// is not installed is skipped, and the log says which ones ran.
func TestStoreCommands(t *testing.T) {
	tests := []struct {
		name   string
		prog   string
		args   []string // before the store path
		python bool
	}{
		{"sqlite3", "sqlite3", nil, false},
		{"python3", "python3", []string{"-m", "sqlite3"}, true},
		{"python", "python", []string{"-m", "sqlite3"}, true},
		{"py", "py", []string{"-3", "-m", "sqlite3"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := exec.LookPath(tt.prog)
			if err != nil {
				t.Skipf("%s not found: %v", tt.prog, err)
			}
			t.Logf("found %s at %s", tt.prog, path)
			if tt.python {
				// The sqlite3 command line module needs Python 3.12.
				probe := append(append([]string{}, tt.args[:len(tt.args)-2]...), "-c", "import sys; print(sys.version_info >= (3, 12))")
				out, err := exec.Command(path, probe...).CombinedOutput()
				if err != nil {
					t.Skipf("%s probe failed: %v: %s", tt.prog, err, out)
				}
				if strings.TrimSpace(string(out)) != "True" {
					t.Skipf("%s is older than 3.12: %s", tt.prog, out)
				}
			}

			dir := filepath.Join(t.TempDir(), ".plans", "12-2026")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			// Forward slashes, as the skill text says.
			store := filepath.ToSlash(filepath.Join(dir, content.PlanDB))

			// python3 -m sqlite3 runs one statement per line, so the PRAGMAs of the prefix
			// each go on a line of their own; PlanSchema has no other same-line statements.
			split := func(s string) string {
				if tt.python {
					return strings.ReplaceAll(s, "; PRAGMA", ";\nPRAGMA")
				}
				return s
			}
			run := func(stdin string) string {
				t.Helper()
				cmd := exec.Command(path, append(append([]string{}, tt.args...), store)...)
				cmd.Stdin = strings.NewReader(stdin)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%s %v: %v\n%s", tt.prog, tt.args, err, out)
				}
				return string(out)
			}

			schema := split(pl.PlanSchema())
			run(schema)
			run(schema) // idempotent

			title := "Store command check"
			kind := pl.PlanKinds[0].Name
			run(split(content.StoreWritePrefix) + "\nINSERT INTO plan (id, title, kind, request) VALUES (1, '" + title + "', '" + kind + "', 'a request');\n")

			if out := run("SELECT title FROM plan;\n"); !strings.Contains(out, title) {
				t.Errorf("SELECT title: got %q, want it to contain %q", out, title)
			}
		})
	}
}
