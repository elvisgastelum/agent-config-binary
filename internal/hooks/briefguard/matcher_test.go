package briefguard_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/hooks/briefguard"
	"github.com/elvisgastelum/agent-config/internal/items/brief"
)

// TestMatcherEqualsTS pins the matcher the brief item installs (internal/items/brief) to
// BRIEF_GUARD_MATCHER of src/brief.ts, and checks that value is the one a recorded TS
// settings.json carries.
func TestMatcherEqualsTS(t *testing.T) {
	wantMatcher := briefguard.RecordedMatcher
	if runtime.GOOS == "windows" {
		// The Windows matcher adds PowerShell after Bash and is otherwise the recorded one.
		wantMatcher = strings.Replace(wantMatcher, "|Bash|", "|Bash|PowerShell|", 1)
	}
	if brief.GuardMatcher != wantMatcher {
		t.Errorf("brief.GuardMatcher = %s\nwant %s", brief.GuardMatcher, wantMatcher)
	}
	if brief.GuardHook != briefguard.Name {
		t.Errorf("brief.GuardHook = %q, want %q", brief.GuardHook, briefguard.Name)
	}
	// A settings.json the TS CLI wrote with the brief guard entry (testdata/golden).
	blob, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "golden", "base", "_blobs",
		"46b9f5a3d656f03d6398a4fb0cf88cbc7c307485a94146c4dfcaa74032614b6a"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(briefguard.RecordedMatcher)
	if !bytes.Contains(blob, append([]byte(`"matcher": `), want...)) {
		t.Errorf("recorded TS settings.json does not carry matcher %s", briefguard.RecordedMatcher)
	}
}
