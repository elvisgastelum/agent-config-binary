package kaneo

import (
	"testing"

	"github.com/elvisgastelum/agent-config/internal/content"
)

func TestOutputs(t *testing.T) {
	outs := Outputs()
	if err := content.CheckOutputs("kaneo", outs); err != nil {
		t.Fatal(err)
	}
	if len(outs) != 3 {
		t.Errorf("got %d outputs, want 3", len(outs))
	}
}
