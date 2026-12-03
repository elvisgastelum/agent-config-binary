package textedit

import (
	"strings"
	"testing"
)

func TestWithBlock(t *testing.T) {
	blk := BlockBegin + "\nX\n" + BlockEnd + "\n"
	tests := []struct {
		name, text, content, want string
	}{
		{"empty", "", "X", blk},
		{"whitespace", "  \n\n", "X", blk},
		{"no newline", "# mine", "X", "# mine\n\n" + blk},
		{"newline", "# Mine\n", "X", "# Mine\n\n" + blk},
		{"many newlines", "# Mine\n\n\n", "X", "# Mine\n\n" + blk},
		{"trimmed content", "", "\n  X \n\n", blk},
		{"update in place", "# Mine\n\n" + BlockBegin + "\nold\n" + BlockEnd + "\n\nAfter\n", "X", "# Mine\n\n" + blk + "\nAfter\n"},
		{"update keeps before and after", "A\n" + BlockBegin + "\nold\n" + BlockEnd + "\nB\n", "X", "A\n" + blk + "B\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := WithBlock(tc.text, tc.content, nil)
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
			if again := WithBlock(got, tc.content, nil); again != got {
				t.Fatalf("not idempotent: %q", again)
			}
		})
	}
}

func TestStripBlock(t *testing.T) {
	blk := BlockBegin + "\nX\n" + BlockEnd + "\n"
	tests := []struct {
		name, text, want string
	}{
		{"restores mine", "# mine\n\n" + blk, "# mine\n"},
		{"restores Mine with text", "# Mine\n\nKeep this.\n\n" + blk, "# Mine\n\nKeep this.\n"},
		{"text after", "A\n\n" + blk + "\nB\n", "A\n\nB\n"},
		{"block only", blk, ""},
		{"no block", "# plain\n", "# plain\n"},
		{"unterminated", BlockBegin + "\nX\n", BlockBegin + "\nX\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := StripBlock(tc.text, nil); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
	for _, orig := range []string{"# mine\n", "# Mine\n\nKeep this.\n"} {
		if got := StripBlock(WithBlock(orig, "X", nil), nil); got != orig {
			t.Fatalf("round trip %q got %q", orig, got)
		}
	}
}

func TestLegacy(t *testing.T) {
	text := "# mine\n\n" + LegacyBlockBegin + "\nold\n" + LegacyBlockEnd + "\n"
	if !HasBlock(text, nil) {
		t.Fatal("legacy block not found")
	}
	got := WithBlock(text, "new", nil)
	if strings.Count(got, BlockBegin) != 1 || strings.Count(got, BlockEnd) != 1 {
		t.Fatalf("current markers not written once: %q", got)
	}
	if strings.Contains(got, "model-ladder") || strings.Contains(got, "old") {
		t.Fatalf("legacy left: %q", got)
	}
	if want := "# mine\n\n" + BlockBegin + "\nnew\n" + BlockEnd + "\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if got := StripBlock(text, nil); got != "# mine\n" {
		t.Fatalf("strip got %q", got)
	}
}

func TestBlockMarkers(t *testing.T) {
	note := "managed by agent-config, edits inside this block are overwritten"
	if got, want := BlockMarkers("kaneo", HTML), [2]string{"<!-- BEGIN agent-config:kaneo: " + note + " -->", "<!-- END agent-config:kaneo -->"}; got != want {
		t.Fatalf("html got %v", got)
	}
	if got, want := BlockMarkers("kaneo", Hash), [2]string{"# BEGIN agent-config:kaneo: " + note, "# END agent-config:kaneo"}; got != want {
		t.Fatalf("hash got %v", got)
	}
	if strings.Contains(BlockMarkers("kaneo", HTML)[0], BlockBegin) {
		t.Fatal("default begin marker matches a per-block marker")
	}
}

func TestSeveralBlocks(t *testing.T) {
	kaneo := Markers{BlockMarkers("kaneo", HTML)}
	commit := Markers{BlockMarkers("commit", HTML)}
	mk := func(m Markers, c string) string {
		return m[0][0] + "\n" + c + "\n" + m[0][1] + "\n"
	}
	ladder := mk(DefaultMarkers(), "ladder")

	text := WithBlock("# Mine\n", "ladder", nil)
	text = WithBlock(text, "k1", kaneo)
	text = WithBlock(text, "c1", commit)
	want := "# Mine\n\n" + ladder + "\n" + mk(kaneo, "k1") + "\n" + mk(commit, "c1")
	if text != want {
		t.Fatalf("got %q want %q", text, want)
	}
	for _, part := range []string{"# Mine", ladder, mk(kaneo, "k1"), mk(commit, "c1")} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in %q", part, text)
		}
	}
	if !HasBlock(text, nil) || !HasBlock(text, kaneo) || !HasBlock(text, commit) {
		t.Fatal("blocks not all found")
	}

	updated := WithBlock(text, "k2", kaneo)
	if updated != strings.Replace(text, mk(kaneo, "k1"), mk(kaneo, "k2"), 1) {
		t.Fatalf("update touched other blocks: %q", updated)
	}

	stripped := StripBlock(text, kaneo)
	for _, part := range []string{"# Mine", ladder, mk(commit, "c1")} {
		if !strings.Contains(stripped, part) {
			t.Fatalf("strip lost %q in %q", part, stripped)
		}
	}
	if HasBlock(stripped, kaneo) {
		t.Fatal("kaneo block remains")
	}
	if want := "# Mine\n\n" + ladder + "\n" + mk(commit, "c1"); StripBlock(text, kaneo) != want {
		t.Fatalf("got %q want %q", StripBlock(text, kaneo), want)
	}
	if got := StripBlock(stripped, commit); !strings.Contains(got, ladder) || HasBlock(got, commit) {
		t.Fatalf("got %q", got)
	}

	// Adding a block leaves the existing ones byte-identical.
	added := WithBlock(text, "d1", Markers{BlockMarkers("docs", HTML)})
	if !strings.HasPrefix(added, text) {
		t.Fatalf("add changed earlier text: %q", added)
	}
}

func TestItemLegacyPair(t *testing.T) {
	legacy := [2]string{
		"<!-- BEGIN kaneo-work-tracking-skill: managed by install.sh, edits inside this block are overwritten -->",
		"<!-- END kaneo-work-tracking-skill -->",
	}
	m := Markers{BlockMarkers("kaneo", HTML), legacy}
	text := "# Mine\n\n" + legacy[0] + "\nold\n" + legacy[1] + "\n"
	got := WithBlock(text, "new", m)
	if strings.Contains(got, "kaneo-work-tracking-skill") || strings.Contains(got, "old\n") {
		t.Fatalf("legacy left: %q", got)
	}
	k := BlockMarkers("kaneo", HTML)
	if want := "# Mine\n\n" + k[0] + "\nnew\n" + k[1] + "\n"; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestHashBlock(t *testing.T) {
	m := Markers{BlockMarkers("plans-mcp", Hash)}
	orig := "model = \"gpt-5\"\n"
	with := WithBlock(orig, "[mcp_servers.plans]\ncommand = \"agent-config\"", m)
	want := orig + "\n" + m[0][0] + "\n[mcp_servers.plans]\ncommand = \"agent-config\"\n" + m[0][1] + "\n"
	if with != want {
		t.Fatalf("got %q want %q", with, want)
	}
	if got := StripBlock(with, m); got != orig {
		t.Fatalf("got %q", got)
	}
}

func TestBlockConflict(t *testing.T) {
	user := "[mcp_servers.kaneo]\nurl = \"https://mine.example.com/api/mcp\"\n"
	m := Markers{BlockMarkers("kaneo", Hash)}
	line := "[mcp_servers.kaneo]"
	tests := []struct {
		name, text, line string
		want             bool
	}{
		{"user defines it", user, line, true},
		{"block present", WithBlock(user, line+"\nurl = \"x\"", m), line, false},
		{"empty line", user, "", false},
		{"indented", "  [mcp_servers.kaneo]  \n", line, true},
		{"absent", "model = \"x\"\n", line, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := BlockConflict(tc.text, m, tc.line); got != tc.want {
				t.Fatalf("got %v", got)
			}
		})
	}
}

func TestJSTrim(t *testing.T) {
	if got := jsTrim("\uFEFF \t x \n"); got != "x" {
		t.Fatalf("got %q", got)
	}
	if got := jsTrim("\u0085x\u0085"); got != "\u0085x\u0085" {
		t.Fatalf("got %q", got)
	}
}

func TestWithBlockMarkerOrder(t *testing.T) {
	// A stray end marker before the block is left alone; the block starts at the second begin.
	text := BlockEnd + "\n" + BlockBegin + "\nx\n" + BlockEnd
	want := BlockEnd + "\n" + BlockBegin + "\ny\n" + BlockEnd + "\n"
	if got := WithBlock(text, "y", nil); got != want {
		t.Fatalf("got %q want %q", got, want)
	}

	// An unterminated current block is skipped in favor of a complete legacy one.
	legacy := "a\n" + BlockBegin + "\nnoend\n" + LegacyBlockBegin + "\nold\n" + LegacyBlockEnd + "\n"
	if !HasBlock(legacy, nil) {
		t.Fatal("legacy block not found after unterminated current block")
	}
	want = "a\n" + BlockBegin + "\nnoend\n" + BlockBegin + "\nnew\n" + BlockEnd + "\n"
	if got := WithBlock(legacy, "new", nil); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestWithBlockLegacyAndCurrent(t *testing.T) {
	// The current block is replaced in place and the legacy block before it is untouched.
	legacy := LegacyBlockBegin + "\nlegacy\n" + LegacyBlockEnd + "\n"
	text := "# Mine\n\n" + legacy + "\n" + BlockBegin + "\nold\n" + BlockEnd + "\n"
	want := "# Mine\n\n" + legacy + "\n" + BlockBegin + "\nnew\n" + BlockEnd + "\n"
	if got := WithBlock(text, "new", nil); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
