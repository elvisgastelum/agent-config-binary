package golden

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var updateDoc = flag.Bool("update", false, "rewrite docs/intentional-differences.md")

const (
	docBegin = "<!-- BEGIN GENERATED: testdata/differences -->"
	docEnd   = "<!-- END GENERATED: testdata/differences -->"
)

// renderDifferences lists every entry of every differences file, whatever the running OS.
func renderDifferences(t *testing.T, dir string) (string, []Entry) {
	t.Helper()
	acceptAll := func([]string) bool { return true }
	var all []Entry
	var files []string
	for _, sub := range []string{dir, filepath.Join(dir, "windows")} {
		entries, err := loadDifferences(sub, acceptAll)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, entries...)
		matches, err := filepath.Glob(filepath.Join(sub, "*.yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			rel, err := filepath.Rel(dir, m)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, filepath.ToSlash(rel))
		}
	}
	sortStrings(files)

	var b strings.Builder
	for i, f := range files {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "### %s\n\n", f)
		type group struct {
			reason, decision string
			paths            []string
		}
		var groups []*group
		for _, e := range all {
			rel, _ := filepath.Rel(dir, e.File)
			if filepath.ToSlash(rel) != f {
				continue
			}
			var g *group
			for _, c := range groups {
				if c.reason == e.Reason && c.decision == e.Decision {
					g = c
				}
			}
			if g == nil {
				g = &group{reason: e.Reason, decision: e.Decision}
				groups = append(groups, g)
			}
			g.paths = append(g.paths, e.Path)
		}
		if len(groups) == 0 {
			b.WriteString("No listed entries.\n")
			continue
		}
		for _, g := range groups {
			fmt.Fprintf(&b, "- %s (decision: %s)\n", strings.Join(strings.Fields(g.reason), " "), g.decision)
			for _, p := range g.paths {
				fmt.Fprintf(&b, "  - `%s`\n", p)
			}
		}
	}
	return b.String(), all
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// TestIntentionalDifferencesDoc keeps docs/intentional-differences.md in step with testdata/differences.
func TestIntentionalDifferencesDoc(t *testing.T) {
	dir := filepath.Join("..", "..", "testdata", "differences")
	docPath := filepath.Join("..", "..", "docs", "intentional-differences.md")
	generated, entries := renderDifferences(t, dir)
	block := docBegin + "\n\n" + generated + "\n" + docEnd

	data, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	start := strings.Index(doc, docBegin)
	end := strings.Index(doc, docEnd)
	if start < 0 || end < start {
		t.Fatalf("%s lacks the %q and %q lines", docPath, docBegin, docEnd)
	}
	end += len(docEnd)

	if doc[start:end] != block {
		if *updateDoc {
			doc = doc[:start] + block + doc[end:]
			if err := os.WriteFile(docPath, []byte(doc), 0o644); err != nil {
				t.Fatal(err)
			}
		} else {
			t.Errorf("%s is out of date with testdata/differences; regenerate it with: go test ./internal/golden -run TestIntentionalDifferencesDoc -update", docPath)
		}
	}

	for _, e := range entries {
		if !strings.Contains(doc, "`"+e.Path+"`") {
			t.Errorf("%s does not list the path `%s`", docPath, e.Path)
		}
	}
	hand := strings.ToLower(doc[:start] + doc[end:])
	for _, want := range []string{"agi hook", "statusline", "shim", "fail-closed", "install.sh", "self-update", "--json", "finish-upgrade"} {
		if !strings.Contains(hand, want) {
			t.Errorf("the hand-written part of %s must mention %q", docPath, want)
		}
	}
}
