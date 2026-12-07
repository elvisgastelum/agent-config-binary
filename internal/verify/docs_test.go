package verify

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// tableValues returns, for each row of the "Stable constants" table of
// docs/verify.md, the first backticked value of the value cell by row label.
func tableValues(t *testing.T) map[string]string {
	t.Helper()
	data, err := os.ReadFile("../../docs/verify.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(data), "## Stable constants")
	if !ok {
		t.Fatal("docs/verify.md has no Stable constants section")
	}
	rows := map[string]string{}
	for _, line := range strings.Split(rest, "\n") {
		if strings.HasPrefix(line, "## ") {
			break
		}
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.SplitN(strings.Trim(line, "| "), "|", 2)
		if len(cells) != 2 {
			continue
		}
		label := strings.TrimSpace(cells[0])
		_, after, ok := strings.Cut(cells[1], "`")
		if !ok {
			continue
		}
		value, _, ok := strings.Cut(after, "`")
		if !ok {
			continue
		}
		rows[label] = value
	}
	if len(rows) == 0 {
		t.Fatal("Stable constants table is missing")
	}
	return rows
}

func TestDocsMatchConstants(t *testing.T) {
	rows := tableValues(t)
	get := func(label string) string {
		v, ok := rows[label]
		if !ok {
			t.Fatalf("docs/verify.md table has no row %q", label)
		}
		return v
	}
	if got := get("Checksums signature bundle asset"); got != BundleAsset {
		t.Errorf("bundle asset = %q, code has %q", got, BundleAsset)
	}
	if got := get("OIDC issuer"); got != Issuer {
		t.Errorf("issuer = %q, code has %q", got, Issuer)
	}
	var ids []string
	for label, v := range rows {
		if strings.HasPrefix(label, "Certificate identity") {
			ids = append(ids, v)
		}
	}
	want := Identities()
	if len(ids) != 2 || len(want) != 2 {
		t.Fatalf("docs list %d identities, code %d, want 2 each", len(ids), len(want))
	}
	slices.Sort(ids)
	slices.Sort(want)
	if !slices.Equal(ids, want) {
		t.Errorf("identities = %q, code has %q", ids, want)
	}
}
