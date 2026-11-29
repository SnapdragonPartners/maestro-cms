//go:build unix

package pdftoppm_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/SnapdragonPartners/maestro-cms/extract"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/internal/testpdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/pdftoppm"
)

func TestRenderFileFIFO(t *testing.T) {
	p := testpdf.FIFO(t)
	r := pdftoppm.New(pdftoppm.WithBinary(testpdf.FakeBin(t, "pdftoppm", "exit 0")),
		pdftoppm.WithPdfinfoBinary(testpdf.FakeInfo(t, 1)))
	testpdf.Within(t, 5*time.Second, func() {
		if _, err := r.RenderFile(context.Background(), p, pdftoppm.RenderOptions{Page: 1}); !errors.Is(err, extract.ErrNotRegularFile) {
			t.Errorf("err = %v", err)
		}
	})
}
