package pdftoppm_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/SnapdragonPartners/maestro-cms/extract"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/internal/testpdf"
	"github.com/SnapdragonPartners/maestro-cms/extract/pdf/pdftoppm"
)

// RenderFile and Render produce the same image, byte for byte, on rotated and
// cropped pages in both formats.
func TestRealRenderFileMatchesRender(t *testing.T) {
	needPoppler(t)
	data := testpdf.Build(testpdf.RotationPages()...)
	p := testpdf.WriteFile(t, data)
	r := pdftoppm.New()
	for page := 1; page <= len(testpdf.Rotations()); page++ {
		for _, f := range []pdftoppm.Format{pdftoppm.PNG, pdftoppm.JPEG} {
			o := pdftoppm.RenderOptions{Page: page, Format: f, DPI: 72}
			want, err := r.Render(context.Background(), data, o)
			if err != nil {
				t.Fatal(err)
			}
			got, err := r.RenderFile(context.Background(), p, o)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Data, want.Data) || got.Width != want.Width || got.Height != want.Height ||
				got.ScaleX != want.ScaleX || got.ScaleY != want.ScaleY {
				t.Errorf("page %d %s: RenderFile differs from Render", page, f)
			}
		}
	}
	if _, err := r.RenderFile(context.Background(), p, pdftoppm.RenderOptions{Page: 99}); !errors.Is(err, pdftoppm.ErrPageOutOfRange) {
		t.Errorf("past the end: %v", err)
	}
}

func TestRenderFileErrors(t *testing.T) {
	r := pdftoppm.New(pdftoppm.WithBinary(testpdf.FakeBin(t, "pdftoppm", "exit 1")),
		pdftoppm.WithPdfinfoBinary(testpdf.FakeInfo(t, 1)))
	missing := filepath.Join(t.TempDir(), "missing.pdf")

	// Options are checked before the file, as before any subprocess.
	if _, err := r.RenderFile(context.Background(), missing, pdftoppm.RenderOptions{Page: 1, DPI: -1}); !errors.Is(err, pdftoppm.ErrInvalidOptions) {
		t.Errorf("invalid options: %v", err)
	}
	if _, err := r.RenderFile(context.Background(), missing, pdftoppm.RenderOptions{Page: 0}); !errors.Is(err, pdftoppm.ErrPageOutOfRange) {
		t.Errorf("page 0: %v", err)
	}
	_, err := r.RenderFile(context.Background(), missing, pdftoppm.RenderOptions{Page: 1})
	if !errors.Is(err, fs.ErrNotExist) || errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("missing: %v", err)
	}
	_, err = r.RenderFile(context.Background(), t.TempDir(), pdftoppm.RenderOptions{Page: 1})
	if !errors.Is(err, extract.ErrNotRegularFile) || errors.Is(err, extract.ErrMalformedSource) {
		t.Errorf("directory: %v", err)
	}
}
