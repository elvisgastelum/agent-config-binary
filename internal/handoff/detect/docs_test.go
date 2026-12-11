package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoFile reads a file relative to the repository root, found by walking up to go.mod.
func repoFile(t *testing.T, rel string) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test directory")
		}
		dir = parent
	}
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// hasConsecutiveInFence reports whether the trimmed lines want appear in order, one after the
// other, inside a single fenced code block of doc.
func hasConsecutiveInFence(doc string, want ...string) bool {
	var block []string
	inFence := false
	check := func() bool {
	outer:
		for i := 0; i+len(want) <= len(block); i++ {
			for j, w := range want {
				if block[i+j] != w {
					continue outer
				}
			}
			return true
		}
		return false
	}
	for _, line := range strings.Split(doc, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if inFence && check() {
				return true
			}
			inFence = !inFence
			block = nil
			continue
		}
		if inFence {
			block = append(block, trimmed)
		}
	}
	return false
}

// TestDocsMatchOlderLayoutMessage pins the install commands in the docs to the lines agi prints.
func TestDocsMatchOlderLayoutMessage(t *testing.T) {
	msg := OlderLayout{Dirs: []string{"/x"}}.Message(func(s string) string { return s })
	for _, line := range []string{TSInstallCommand, GoInstallCommand} {
		if !strings.Contains(msg, "    "+line+"\n") {
			t.Errorf("OlderLayout message lacks the indented line %q", line)
		}
	}
	for _, file := range []string{"README.md", "docs/upgrading.md"} {
		if !hasConsecutiveInFence(repoFile(t, file), TSInstallCommand, GoInstallCommand) {
			t.Errorf("%s lacks a fenced code block with the lines %q then %q", file, TSInstallCommand, GoInstallCommand)
		}
	}
}

func TestReleaseNotesLinkUpgrading(t *testing.T) {
	if !strings.Contains(repoFile(t, ".github/release-notes.md"), "docs/upgrading.md") {
		t.Error(".github/release-notes.md must mention docs/upgrading.md")
	}
}
