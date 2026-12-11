package migrate

import (
	"path/filepath"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/jsonc"
)

// TestRelocateNativeSeparator checks that a backup under a moved stamp folder is matched with
// the OS separator (filepath.Join builds both), and that a sibling stamp sharing the prefix is
// left alone. On Windows this departs on purpose from migrate.ts, which matches `${from}/`.
func TestRelocateNativeSeparator(t *testing.T) {
	from := filepath.Join(t.TempDir(), "backups", "2025-01-02T03-04-05-000Z")
	to := from + "-2"
	moves := []move{{from: from, to: to}}
	for _, c := range []struct{ in, want string }{
		{filepath.Join(from, "mirror", "a.md"), filepath.Join(to, "mirror", "a.md")},
		{from + "-1" + string(filepath.Separator) + "a.md", from + "-1" + string(filepath.Separator) + "a.md"},
	} {
		got, err := relocate(moves, jsonc.NewString(c.in))
		if err != nil {
			t.Fatal(err)
		}
		if got.Str != c.want {
			t.Errorf("relocate(%q) = %q, want %q", c.in, got.Str, c.want)
		}
	}
}
