package testpdf

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// WriteFile writes data to a new file in a temporary directory and returns its
// absolute path.
func WriteFile(t *testing.T, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "doc.pdf")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Within runs fn in a goroutine and fails the test if it hasn't returned
// within d, so a call that blocks forever (for example in open(2) on a FIFO)
// fails instead of hanging the suite. The goroutine is leaked on failure.
func Within(t *testing.T, d time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("call did not return within %s", d)
	}
}
