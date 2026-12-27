//go:build !windows

package runner

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// SBX-23: a FIFO planted as result.tar must fail immediately without blocking
// the worker slot.
func TestReadResultRejectsFIFO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "result.tar")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := readResult(path)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO accepted as result")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("readResult blocked on FIFO")
	}
}
