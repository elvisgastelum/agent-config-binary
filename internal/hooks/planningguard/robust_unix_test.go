//go:build !windows

package planningguard

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestTranscriptPaths(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(writeTranscript(t, dir, planningLine), link); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for path, want := range map[any]bool{
			nil: false, 1.5: false, "": false, dir: false, fifo: false,
			filepath.Join(dir, "missing"): false, link: true,
		} {
			if got := transcriptActive(path); got != want {
				t.Errorf("transcriptActive(%v) = %v, want %v", path, got, want)
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("transcript read blocked")
	}
}
