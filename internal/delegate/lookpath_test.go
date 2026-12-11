package delegate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/paths"
)

// TestLookPathWindows pins the Windows search: .com before .exe, an extensionless file never
// runs, and a name given with its extension is found as is.
func TestLookPathWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the Windows PATH search")
	}
	dir := t.TempDir()
	for _, name := range []string{"x.com", "x.exe", "y", "z.exe"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := paths.New(map[string]string{"PATH": dir}, paths.Current(), func() string { return dir })
	for _, c := range []struct {
		bin, want string
	}{
		{"x", "x.com"},
		{"y", ""},
		{"z", "z.exe"},
		{"z.exe", "z.exe"},
	} {
		got, found := lookPath(p, c.bin)
		want := ""
		if c.want != "" {
			want = filepath.Join(dir, c.want)
		}
		if found != (c.want != "") || got != want {
			t.Errorf("lookPath(%q) = %q, %v; want %q", c.bin, got, found, want)
		}
	}
}
