//go:build unix

package testpdf

import (
	"path/filepath"
	"syscall"
	"testing"
)

// FIFO creates a named pipe with no writer in a temporary directory and
// returns its path. Opening it for reading without O_NONBLOCK blocks forever.
func FIFO(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "pipe.pdf")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
