package hookcmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReadmeInstall pins the README's install section to the line and link agi doctor prints.
func TestReadmeInstall(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	readme := string(data)
	_, install, ok := strings.Cut(readme, "\n## Install\n")
	if !ok {
		t.Fatal("README.md has no Install section")
	}
	install, _, _ = strings.Cut(install, "\n## ")
	for _, want := range []string{"\n" + InstallCommand + "\n", "\n" + InstallURL + "\n"} {
		if !strings.Contains(install, want) {
			t.Errorf("README.md Install section lacks the line %q", strings.TrimSpace(want))
		}
	}
}
