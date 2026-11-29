//go:build unix

package extract

import (
	"context"
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO with no writer would block a plain open forever. Every entry point
// must reject it promptly.
func TestFIFORejectedWithoutBlocking(t *testing.T) {
	p := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRegistry()
	r.Register(MediaTypeText, readStub{})
	r.Register("application/pdf", &fileStub{})
	calls := map[string]func() error{
		"OpenRegularFile": func() error { _, _, _, err := OpenRegularFile(p); return err },
		"ExtractFile reader": func() error {
			_, err := r.ExtractFile(context.Background(), MediaTypeText, p, "p")
			return err
		},
		"ExtractFile file": func() error {
			_, err := r.ExtractFile(context.Background(), "application/pdf", p, "p")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- call() }()
			select {
			case err := <-done:
				if !errors.Is(err, ErrNotRegularFile) {
					t.Errorf("err = %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("blocked on a FIFO")
			}
		})
	}
}
