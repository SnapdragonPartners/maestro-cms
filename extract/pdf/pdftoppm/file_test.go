package pdftoppm_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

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

// WithTimeoutPerMiB scales both subprocesses' timeouts, for path and byte
// input alike. The fake pdfinfo and pdftoppm each sleep past the base timeout.
func TestRenderTimeoutPerMiB(t *testing.T) {
	needPNG := func(t *testing.T) []byte {
		t.Helper()
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 612, 792))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	pngPath := filepath.Join(t.TempDir(), "page.png")
	if err := os.WriteFile(pngPath, needPNG(t), 0o600); err != nil {
		t.Fatal(err)
	}
	info := testpdf.FakeBin(t, "pdfinfo", "sleep 1; printf 'Pages: 1\\nPage    1 rot:   0\\nPage    1 CropBox: 0 0 612 792\\n'")
	ppm := testpdf.FakeBin(t, "pdftoppm", "sleep 1; cat '"+pngPath+"'")
	p := testpdf.WriteFile(t, []byte("%PDF"))
	o := pdftoppm.RenderOptions{Page: 1, DPI: 72}

	base := pdftoppm.New(pdftoppm.WithBinary(ppm), pdftoppm.WithPdfinfoBinary(info), pdftoppm.WithTimeout(200*time.Millisecond))
	if _, err := base.RenderFile(context.Background(), p, o); !errors.Is(err, extract.ErrMalformedSource) {
		t.Fatalf("base timeout should fire: %v", err)
	}
	scaled := pdftoppm.New(pdftoppm.WithBinary(ppm), pdftoppm.WithPdfinfoBinary(info), pdftoppm.WithTimeout(200*time.Millisecond),
		pdftoppm.WithTimeoutPerMiB(5*time.Second))
	img, err := scaled.RenderFile(context.Background(), p, o)
	if err != nil || img.Width != 612 || img.Height != 792 {
		t.Fatalf("scaled, file: %v", err)
	}
	if _, err := scaled.Render(context.Background(), []byte("%PDF"), o); err != nil {
		t.Errorf("scaled, bytes: %v", err)
	}
}
