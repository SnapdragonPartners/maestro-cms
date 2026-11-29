//go:build unix

package pdf_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnapdragonPartners/maestro-cms/extract"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/internal/testpdf"
)

func TestExtractFileFIFO(t *testing.T) {
	p := testpdf.FIFO(t)
	var got []byte
	testpdf.Within(t, 5*time.Second, func() {
		_, err := pdf.New(pdf.WithEngine(bytesEngine{got: &got})).ExtractFile(context.Background(), p, "p")
		if !errors.Is(err, extract.ErrNotRegularFile) {
			t.Errorf("err = %v", err)
		}
	})
}
