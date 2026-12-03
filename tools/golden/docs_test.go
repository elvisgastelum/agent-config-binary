package main

import (
	"os"
	"testing"
)

func TestGoldenDocCoversRulesAndSteps(t *testing.T) {
	data, err := os.ReadFile("../../docs/golden.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := string(data)
	for _, r := range Rules() {
		if !contains(doc, r.Token) {
			t.Errorf("docs/golden.md does not mention normalisation token %s", r.Token)
		}
	}
	for _, gs := range goldenSteps {
		name := gs.name
		if !contains(doc, name) {
			t.Errorf("docs/golden.md does not mention step %s", name)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
