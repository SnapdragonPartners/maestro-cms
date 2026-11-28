//go:build unix

package pdftotext_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnapdragonPartners/maestro-cms/extract"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/internal/testpdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/pdftotext"
)

func TestFileMethodsRejectFIFO(t *testing.T) {
	p := testpdf.FIFO(t)
	e := pdftotext.New(pdftotext.WithBinary(fakeBin(t, "pdftotext", "exit 0")), pdftotext.WithPdfinfoBinary(fakeInfo(t, 1)))
	testpdf.Within(t, 5*time.Second, func() {
		if _, err := e.PagesFile(context.Background(), p); !errors.Is(err, extract.ErrNotRegularFile) {
			t.Errorf("PagesFile: %v", err)
		}
	})
	testpdf.Within(t, 5*time.Second, func() {
		if _, err := e.LayoutFile(context.Background(), p); !errors.Is(err, extract.ErrNotRegularFile) {
			t.Errorf("LayoutFile: %v", err)
		}
	})
}
