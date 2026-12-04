package all_test

import (
	"slices"
	"testing"

	"github.com/elvisgastelum/agent-config/internal/catalog"
	_ "github.com/elvisgastelum/agent-config/internal/items/all"
)

// TestCatalogOrder pins the registry to the 0.26 catalog: every item once, in CATALOG order.
func TestCatalogOrder(t *testing.T) {
	want := []string{"model-ladder", "kaneo", "commit", "continue", "brief", "planning", "t3-code-integration", "figma-source-of-truth", "statusline", "bypass-permissions", "fix-claude-code-permissions"}
	var got []string
	for _, it := range catalog.Items() {
		got = append(got, it.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("catalog.Items() = %v, want %v", got, want)
	}
}
