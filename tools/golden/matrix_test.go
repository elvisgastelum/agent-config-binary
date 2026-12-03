package main

import (
	"slices"
	"testing"
)

func TestMatrixUniqueNames(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Scenarios() {
		if seen[s.Name] {
			t.Errorf("duplicate scenario %q", s.Name)
		}
		seen[s.Name] = true
	}
}

func TestMatrixCoversItems(t *testing.T) {
	if len(Items()) != 11 {
		t.Fatalf("items = %d, want 11", len(Items()))
	}
	covered := map[string]bool{}
	for _, s := range Scenarios() {
		covered[s.Item] = true
	}
	for _, it := range Items() {
		if !covered[it] {
			t.Errorf("item %q has no scenario", it)
		}
	}
	for it := range covered {
		if !slices.Contains(Items(), it) {
			t.Errorf("scenario item %q not in Items()", it)
		}
	}
}

func TestMatrixProjectScenarios(t *testing.T) {
	allowed := []string{"model-ladder", "kaneo", "commit", "continue", "brief", "planning", "t3-code-integration", "figma-source-of-truth"}
	for _, s := range Scenarios() {
		if s.Project && !slices.Contains(allowed, s.Item) {
			t.Errorf("project scenario %q for item %q", s.Name, s.Item)
		}
	}
}

func TestMatrixRefusals(t *testing.T) {
	names := map[string]bool{}
	for _, s := range Scenarios() {
		names[s.Name] = true
	}
	for _, n := range []string{"model-ladder-project-claude", "kaneo-user-claude-no-url", "statusline-user-codex", "bypass-permissions-user-codex", "model-ladder-user-all", "model-ladder-user-claude-existing"} {
		if !names[n] {
			t.Errorf("missing scenario %q", n)
		}
	}
}

func TestMatrixDeterministic(t *testing.T) {
	a, b := Scenarios(), Scenarios()
	for i := range a {
		if a[i].Name != b[i].Name || !slices.Equal(a[i].Settings, b[i].Settings) {
			t.Fatalf("order differs at %d", i)
		}
	}
	if a[0].Name != "model-ladder-user-claude" {
		t.Errorf("first scenario %q", a[0].Name)
	}
}
